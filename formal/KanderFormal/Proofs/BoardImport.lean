import KanderFormal.Proofs.BoardImportModel
import KanderFormal.Proofs.Scalar

/-! Safety certificate and graph-level merge closure proofs for `Machines.BoardImport`.

Trusted computing base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by exhaustive `depth := 1` differential vector replay and source SHA-256 checks
   in `scripts/formal-check.sh`.
3. OS/filesystem guarantees in the server shell: project/snapshot lock exclusion
   (`p.maintenance`, `p.mu`, `board.WithImportSnapshot`), atomic renames/writes,
   symlink/reparse-point refusal, SHA-256 collision resistance, and faithful file
   ownership/digest projection from disk into kernel event arguments. -/
namespace KanderFormal.Proofs.BoardImport

open KanderFormal KanderFormal.Machines.BoardImport KanderFormal.Proofs.Scalar

private abbrev M := boardImportMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Kernel invariant preserved across every reachable state:
- the state conforms to declared types;
- `recordSame` and `recordDifferent` are mutually exclusive;
- `conflictRecorded` and `propagateOwners` both agree with `recordDifferent`;
- `changed = true` implies `cardBlocked = true` and `cardIdentical = false`;
- `keepDefaulted = true` holds iff `cardAction` is `add` (`enumV 2`). -/
def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧
  ¬(lookup "recordSame" s = some (boolV true) ∧ lookup "recordDifferent" s = some (boolV true)) ∧
  lookup "conflictRecorded" s = lookup "recordDifferent" s ∧
  lookup "propagateOwners" s = lookup "recordDifferent" s ∧
  (lookup "changed" s = some (boolV true) →
    lookup "cardBlocked" s = some (boolV true) ∧ lookup "cardIdentical" s = some (boolV false)) ∧
  (lookup "keepDefaulted" s = some (boolV true) ↔ lookup "cardAction" s = some (enumV 2))

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, ?_, ?_, ?_, ?_, ?_⟩ <;>
    simp [initial, M, boardImportMachine, lookup, initVal, boolV, enumV]

private theorem lookup_apply_present {p : Params} {s : State} {us : List (String × Val)}
    {f : String} {v : Val} (hc : M.StateConforms p s)
    (hf : f ∈ M.fields.map FieldDecl.name) (hu : lookup f us = some v) :
    lookup f (applyUpdates s us) = some v := by
  obtain ⟨w, hw⟩ := lookup_some_of_mem (hc.1.symm ▸ hf)
  rw [lookup_applyUpdates, hu, hw]
  rfl

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hmut, hconf, hprop, hchg, hkeep⟩ := hi
  have hc' := step_preserves_conforms hc hstep
  obtain ⟨ev, args, us, hfind, hargs, _, hus, rfl⟩ := step_accepted hstep
  have hevMem : ev ∈ M.events := lookup_map_mem hfind
  have unch := fun f (hnot : ∀ x, (f, x) ∉ ev.assigns) =>
    step_unassigned_unchanged hstep hfind hnot
  simp only [M, boardImportMachine, List.mem_cons, List.not_mem_nil, or_false] at hevMem
  rcases hevMem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · refine ⟨hc', ?_, ?_, ?_, ?_, ?_⟩
    · rw [unch "recordSame" (by simp), unch "recordDifferent" (by simp)]; exact hmut
    · rw [unch "conflictRecorded" (by simp), unch "recordDifferent" (by simp)]; exact hconf
    · rw [unch "propagateOwners" (by simp), unch "recordDifferent" (by simp)]; exact hprop
    · rw [unch "changed" (by simp), unch "cardBlocked" (by simp), unch "cardIdentical" (by simp)]; exact hchg
    · rw [unch "keepDefaulted" (by simp), unch "cardAction" (by simp)]; exact hkeep
  · refine ⟨hc', ?_, ?_, ?_, ?_, ?_⟩
    · rw [unch "recordSame" (by simp), unch "recordDifferent" (by simp)]; exact hmut
    · rw [unch "conflictRecorded" (by simp), unch "recordDifferent" (by simp)]; exact hconf
    · rw [unch "propagateOwners" (by simp), unch "recordDifferent" (by simp)]; exact hprop
    · rw [unch "changed" (by simp), unch "cardBlocked" (by simp), unch "cardIdentical" (by simp)]; exact hchg
    · rw [unch "keepDefaulted" (by simp), unch "cardAction" (by simp)]; exact hkeep
  · obtain ⟨bs, hbs, hlen⟩ := args_bools
      (by intro d hd; simp at hd; rcases hd with rfl | rfl | rfl | rfl <;> rfl) hargs
    rcases bs with _ | ⟨b1, _ | ⟨b2, _ | ⟨b3, _ | ⟨b4, _ | _⟩⟩⟩⟩ <;> simp at hlen
    rw [hbs] at hargs
    have hargsEq : some [("inTarget", boolV b1), ("filesSame", boolV b2),
        ("targetClaim", boolV b3), ("targetBlocked", boolV b4)] = some args := hargs
    injection hargsEq with hargsEq; subst hargsEq
    have hchgF : lookup "changed" (applyUpdates s us) = some (boolV false) := by
      cases b1 <;> cases b2 <;> cases b3 <;> cases b4 <;>
        (have husEq : some [("cardIdentical", _), ("cardBlocked", _), ("changed", boolV false)] = some us := hus;
         injection husEq with husEq; subst husEq;
         exact lookup_apply_present hc (by decide) rfl)
    refine ⟨hc', ?_, ?_, ?_, ?_, ?_⟩
    · rw [unch "recordSame" (by simp), unch "recordDifferent" (by simp)]; exact hmut
    · rw [unch "conflictRecorded" (by simp), unch "recordDifferent" (by simp)]; exact hconf
    · rw [unch "propagateOwners" (by simp), unch "recordDifferent" (by simp)]; exact hprop
    · intro hT; rw [hchgF] at hT; cases hT
    · rw [unch "keepDefaulted" (by simp), unch "cardAction" (by simp)]; exact hkeep
  · obtain ⟨bs, hbs, hlen⟩ := args_bools
      (by intro d hd; simp at hd; rcases hd with rfl | rfl <;> rfl) hargs
    rcases bs with _ | ⟨b1, _ | ⟨b2, _ | _⟩⟩ <;> simp at hlen
    rw [hbs] at hargs
    have hargsEq : some [("inTarget", boolV b1), ("filesSame", boolV b2)] = some args := hargs
    injection hargsEq with hargsEq; subst hargsEq
    have husEq : some [("recordSame", boolV (b1 && b2)), ("recordDifferent", boolV (b1 && !b2)),
        ("conflictRecorded", boolV (b1 && !b2)), ("propagateOwners", boolV (b1 && !b2))] = some us := by
      cases b1 <;> cases b2 <;> exact hus
    injection husEq with husEq; subst husEq
    refine ⟨hc', ?_, ?_, ?_, ?_, ?_⟩
    · rw [lookup_apply_present hc (by decide) rfl, lookup_apply_present hc (by decide) rfl]
      cases b1 <;> cases b2 <;> simp [boolV]
    · rw [lookup_apply_present hc (by decide) rfl, lookup_apply_present hc (by decide) rfl]
    · rw [lookup_apply_present hc (by decide) rfl, lookup_apply_present hc (by decide) rfl]
    · rw [unch "changed" (by simp), unch "cardBlocked" (by simp), unch "cardIdentical" (by simp)]; exact hchg
    · rw [unch "keepDefaulted" (by simp), unch "cardAction" (by simp)]; exact hkeep
  · obtain ⟨bs, hbs, hlen⟩ := args_bools
      (by intro d hd; simp at hd; rcases hd with rfl | rfl | rfl <;> rfl) hargs
    rcases bs with _ | ⟨b1, _ | ⟨b2, _ | ⟨b3, _ | _⟩⟩⟩ <;> simp at hlen
    rw [hbs] at hargs
    have hargsEq : some [("ownerInSource", boolV b1), ("ownerIdentical", boolV b2),
        ("ownerBlocked", boolV b3)] = some args := hargs
    injection hargsEq with hargsEq; subst hargsEq
    have hchgF : lookup "changed" (applyUpdates s us) = some (boolV false) := by
      cases b1 <;> cases b2 <;> cases b3 <;>
        (have husEq : some [("cardIdentical", _), ("cardBlocked", _), ("changed", boolV false)] = some us := hus;
         injection husEq with husEq; subst husEq;
         exact lookup_apply_present hc (by decide) rfl)
    refine ⟨hc', ?_, ?_, ?_, ?_, ?_⟩
    · rw [unch "recordSame" (by simp), unch "recordDifferent" (by simp)]; exact hmut
    · rw [unch "conflictRecorded" (by simp), unch "recordDifferent" (by simp)]; exact hconf
    · rw [unch "propagateOwners" (by simp), unch "recordDifferent" (by simp)]; exact hprop
    · intro hT; rw [hchgF] at hT; cases hT
    · rw [unch "keepDefaulted" (by simp), unch "cardAction" (by simp)]; exact hkeep
  · obtain ⟨bs, hbs, hlen⟩ := args_bools
      (by intro d hd; simp at hd; rcases hd with rfl | rfl | rfl | rfl | rfl | rfl <;> rfl) hargs
    rcases bs with _ | ⟨b1, _ | ⟨b2, _ | ⟨b3, _ | ⟨b4, _ | ⟨b5, _ | ⟨b6, _ | _⟩⟩⟩⟩⟩⟩ <;> simp at hlen
    rw [hbs] at hargs
    have hargsEq : some [("recordSame", boolV b1), ("isOperation", boolV b2), ("anyOwnerBlocked", boolV b3),
        ("targetInSource", boolV b4), ("targetIdentical", boolV b5), ("targetBlocked", boolV b6)] = some args := hargs
    injection hargsEq with hargsEq; subst hargsEq
    let trig := !b1 && !b2 && b3 && b4 && !b5 && !b6
    have husEq : some [("cardIdentical", boolV b5), ("cardBlocked", boolV (b6 || trig)),
        ("changed", boolV trig)] = some us := by
      cases b1 <;> cases b2 <;> cases b3 <;> cases b4 <;> cases b5 <;> cases b6 <;> exact hus
    injection husEq with husEq; subst husEq
    refine ⟨hc', ?_, ?_, ?_, ?_, ?_⟩
    · rw [unch "recordSame" (by simp), unch "recordDifferent" (by simp)]; exact hmut
    · rw [unch "conflictRecorded" (by simp), unch "recordDifferent" (by simp)]; exact hconf
    · rw [unch "propagateOwners" (by simp), unch "recordDifferent" (by simp)]; exact hprop
    · rw [lookup_apply_present hc (by decide) rfl, lookup_apply_present hc (by decide) rfl,
        lookup_apply_present hc (by decide) rfl]
      cases b1 <;> cases b2 <;> cases b3 <;> cases b4 <;> cases b5 <;> cases b6 <;> simp [trig, boolV]
    · rw [unch "keepDefaulted" (by simp), unch "cardAction" (by simp)]; exact hkeep
  · refine ⟨hc', ?_, ?_, ?_, ?_, ?_⟩
    · rw [unch "recordSame" (by simp), unch "recordDifferent" (by simp)]; exact hmut
    · rw [unch "conflictRecorded" (by simp), unch "recordDifferent" (by simp)]; exact hconf
    · rw [unch "propagateOwners" (by simp), unch "recordDifferent" (by simp)]; exact hprop
    · rw [unch "changed" (by simp), unch "cardBlocked" (by simp), unch "cardIdentical" (by simp)]; exact hchg
    · rw [unch "keepDefaulted" (by simp), unch "cardAction" (by simp)]; exact hkeep
  · refine ⟨hc', ?_, ?_, ?_, ?_, ?_⟩
    · rw [unch "recordSame" (by simp), unch "recordDifferent" (by simp)]; exact hmut
    · rw [unch "conflictRecorded" (by simp), unch "recordDifferent" (by simp)]; exact hconf
    · rw [unch "propagateOwners" (by simp), unch "recordDifferent" (by simp)]; exact hprop
    · rw [unch "changed" (by simp), unch "cardBlocked" (by simp), unch "cardIdentical" (by simp)]; exact hchg
    · rw [unch "keepDefaulted" (by simp), unch "cardAction" (by simp)]; exact hkeep
  · obtain ⟨bs, hbs, hlen⟩ := args_bools
      (by intro d hd; simp at hd; rcases hd with rfl | rfl <;> rfl) hargs
    rcases bs with _ | ⟨b1, _ | ⟨b2, _ | _⟩⟩ <;> simp at hlen
    rw [hbs] at hargs
    have hargsEq : some [("identical", boolV b1), ("blocked", boolV b2)] = some args := hargs
    injection hargsEq with hargsEq; subst hargsEq
    have husEq : some [("cardAction", enumV (if b1 then 0 else if b2 then 1 else 2)),
        ("keepDefaulted", boolV (!b1 && !b2))] = some us := by
      cases b1 <;> cases b2 <;> exact hus
    injection husEq with husEq; subst husEq
    refine ⟨hc', ?_, ?_, ?_, ?_, ?_⟩
    · rw [unch "recordSame" (by simp), unch "recordDifferent" (by simp)]; exact hmut
    · rw [unch "conflictRecorded" (by simp), unch "recordDifferent" (by simp)]; exact hconf
    · rw [unch "propagateOwners" (by simp), unch "recordDifferent" (by simp)]; exact hprop
    · rw [unch "changed" (by simp), unch "cardBlocked" (by simp), unch "cardIdentical" (by simp)]; exact hchg
    · rw [lookup_apply_present hc (by decide) rfl, lookup_apply_present hc (by decide) rfl]
      cases b1 <;> cases b2 <;> simp [boolV, enumV]
  · refine ⟨hc', ?_, ?_, ?_, ?_, ?_⟩
    · rw [unch "recordSame" (by simp), unch "recordDifferent" (by simp)]; exact hmut
    · rw [unch "conflictRecorded" (by simp), unch "recordDifferent" (by simp)]; exact hconf
    · rw [unch "propagateOwners" (by simp), unch "recordDifferent" (by simp)]; exact hprop
    · rw [unch "changed" (by simp), unch "cardBlocked" (by simp), unch "cardIdentical" (by simp)]; exact hchg
    · rw [unch "keepDefaulted" (by simp), unch "cardAction" (by simp)]; exact hkeep

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

/-! ## Graph-level transitive closure and merge safety theorems -/

variable {C R : Nat}

/-- Direct conflict propagation never clears or mutates `identical`. -/
theorem identical_preserved (inp : MergeInput C R) :
    finalIdentical inp = initIdentical inp :=
  applyDirectRecords_preserves_ident inp (List.finRange R) (initIdentical inp) (initBlocked0 inp)

theorem directState_preserves_initBlocked (inp : MergeInput C R) (c : Fin C)
    (h : initBlocked0 inp c = true) : (directState inp).2 c = true :=
  applyDirectRecords_monotone inp (List.finRange R) (initIdentical inp) (initBlocked0 inp) c h

theorem directState_blocks_different_owner (inp : MergeInput C R) (r : Fin R) (c : Fin C)
    (hdiff : recDifferent inp r = true) (hmem : c ∈ inp.recOwners r) (hsrc : inp.inSource c = true) :
    (directState inp).2 c = true := by
  have hprop : recPropagateOwners inp r = true := by
    unfold recDifferent at hdiff; unfold recPropagateOwners
    rw [boolField_classifyRecord_diff] at hdiff; rw [boolField_classifyRecord_prop]; exact hdiff
  exact applyDirectRecords_blocks_mem inp (List.finRange R) (initIdentical inp) (initBlocked0 inp)
    r c (List.mem_finRange r) hprop hmem hsrc

/-- Each sweep of `closureRound` is inflationary on `blocked`. -/
theorem closure_step_inflationary (inp : MergeInput C R) (ident blk : Fin C → Bool) (c : Fin C)
    (h : blk c = true) : (closureRound inp ident blk).1 c = true :=
  applySharedRecords_inflationary inp ident (List.finRange R) blk false c h

/-- Each sweep of `closureRound` is monotone in `blocked`. -/
theorem closure_step_monotone (inp : MergeInput C R) (ident b₁ b₂ : Fin C → Bool)
    (hle : ∀ c, b₁ c = true → b₂ c = true) :
    ∀ c, (closureRound inp ident b₁).1 c = true → (closureRound inp ident b₂).1 c = true :=
  applySharedRecords_monotone inp ident (List.finRange R) b₁ b₂ hle false false

/-- For any finite `C` card universe and `R` control records, `C` closure rounds
always reach a true fixed point (`changed = false`). -/
theorem closure_terminates_in_n_steps (inp : MergeInput C R) :
    (closureRound inp (finalIdentical inp) (finalBlocked inp)).2 = false := by
  unfold finalIdentical finalBlocked
  exact closureIter_fixpoint C inp (directState inp).1 (directState inp).2 (Nat.sub_le C _)

/-- Fixed-point completeness: at the closure fixed point, no non-identical source card
sharing a non-`same`, non-`operation` record with a blocked owner can remain unblocked. -/
theorem closure_fixedpoint_complete (inp : MergeInput C R) (r : Fin R) (u v : Fin C)
    (hnsame : recSame inp r = false) (hnop : inp.recIsOperation r = false)
    (hu : u ∈ inp.recOwners r) (hv : v ∈ inp.recOwners r)
    (hublk : finalBlocked inp u = true) (hvsrc : inp.inSource v = true) :
    finalBlocked inp v = true ∨ finalIdentical inp v = true := by
  have hfix := closure_terminates_in_n_steps inp
  exact closed_of_complete_no_change inp (finalIdentical inp) (finalBlocked inp)
    (List.finRange R) List.mem_finRange hfix r u v hnsame hnop hu hv hublk hvsrc

/-- Arbitrary per-round traversal schedule termination, fixed-point completeness,
and confluence (matching Go's randomized `for key := range` map iteration in both
the direct-conflict pass and every round of the closure loop): for ANY complete
direct-pass order `rs0` and ANY per-round complete schedule `sched`, the closure
terminates in at most `C` rounds at the EXACT SAME unique least fixed point as
`finalBlocked`, satisfies `IsClosed`, and leaves every subsequent sweep unchanged. -/
theorem closure_arbitrary_schedule_confluence (inp : MergeInput C R)
    (rs0 : List (Fin R)) (hfull0 : ∀ r : Fin R, r ∈ rs0)
    (sched : Nat → List (Fin R)) (hsched : CompleteSchedule R sched) :
    let ds := directStateWith inp rs0
    let out := closureIterWith sched 0 C inp ds.1 ds.2
    ds.1 = finalIdentical inp ∧
    out = finalBlocked inp ∧
    IsClosed inp (finalIdentical inp) out ∧
    (∀ rs : List (Fin R), (closureRoundWith inp (finalIdentical inp) rs out).2 = false) := by
  intro ds out
  have hds : ds = directState inp := directStateWith_eq_directState inp rs0 hfull0
  have hident : ds.1 = finalIdentical inp := by rw [hds]; rfl
  have houtDef : out = closureIterWith sched 0 C inp (directState inp).1 (directState inp).2 := by
    simp only [out, hds]
  have hclosedOut : IsClosed inp (finalIdentical inp) out := by
    rw [houtDef]
    exact closureIterWith_isClosed sched hsched 0 C inp (directState inp).1 (directState inp).2 (Nat.sub_le C _)
  have hclosedFinal : IsClosed inp (finalIdentical inp) (finalBlocked inp) :=
    fun r u v hns hno hu hv hub hvs =>
      closure_fixedpoint_complete inp r u v hns hno hu hv hub hvs
  have hleOutFinal : leBlk out (finalBlocked inp) := by
    rw [houtDef]
    have hbase : leBlk (directState inp).2 (finalBlocked inp) :=
      closureIter_inflationary C inp (directState inp).1 (directState inp).2
    exact closureIterWith_le_closed sched 0 C inp (directState inp).1 (directState inp).2 (finalBlocked inp)
      hclosedFinal hbase
  have hleFinalOut : leBlk (finalBlocked inp) out := by
    have hbase : leBlk (directState inp).2 out := by
      rw [houtDef]
      exact closureIterWith_inflationary sched 0 C inp (directState inp).1 (directState inp).2
    have hfixed : finalBlocked inp = closureIterWith (fun _ => List.finRange R) 0 C inp (directState inp).1 (directState inp).2 := by
      have haux : ∀ k round blk,
          closureIter k inp (directState inp).1 blk =
            closureIterWith (fun _ => List.finRange R) round k inp (directState inp).1 blk := by
        intro k
        induction k with
        | zero => intro _ _; rfl
        | succ k' ih =>
          intro round blk
          unfold closureIter closureIterWith closureRound closureRoundWith
          dsimp only
          split
          · exact ih (round + 1) _
          · rfl
      exact haux C 0 (directState inp).2
    rw [hfixed]
    exact closureIterWith_le_closed (fun _ => List.finRange R) 0 C inp (directState inp).1 (directState inp).2 out
      hclosedOut hbase
  have houtEq : out = finalBlocked inp := by
    funext c
    cases h1 : out c <;> cases h2 : finalBlocked inp c
    · rfl
    · have := hleFinalOut c h2; rw [h1] at this; cases this
    · have := hleOutFinal c h1; rw [h2] at this; cases this
    · rfl
  refine ⟨hident, houtEq, hclosedOut, ?_⟩
  intro rs
  unfold closureRoundWith
  rw [applySharedRecords_closed_invariant inp (finalIdentical inp) out hclosedOut rs false]

/-- No non-`operation` record that has any blocked owner is ever selected for copy. -/
theorem shared_evidence_never_copied_with_blocked_owner (inp : MergeInput C R) (r : Fin R)
    (hnop : inp.recIsOperation r = false) (u : Fin C) (hu : u ∈ inp.recOwners r)
    (hublk : finalBlocked inp u = true) :
    recordActionOf inp r = 1 := by
  have hany : (inp.recOwners r).any (finalBlocked inp) = true :=
    List.any_eq_true.mpr ⟨u, hu, hublk⟩
  unfold recordActionOf
  rw [enumField_selectRecord]
  simp [hnop, hany]

private theorem finalBlocked_ge_init (inp : MergeInput C R) (c : Fin C)
    (h : initBlocked0 inp c = true) : finalBlocked inp c = true :=
  closureIter_inflationary C inp (directState inp).1 (directState inp).2 c
    (directState_preserves_initBlocked inp c h)

private theorem finalBlocked_ge_different_owner (inp : MergeInput C R) (r : Fin R) (c : Fin C)
    (hdiff : recDifferent inp r = true) (hmem : c ∈ inp.recOwners r) (hsrc : inp.inSource c = true) :
    finalBlocked inp c = true :=
  closureIter_inflationary C inp (directState inp).1 (directState inp).2 c
    (directState_blocks_different_owner inp r c hdiff hmem hsrc)

/-- When `skipConflicts = false` and the kernel admits the merge, no record is
conflicting, no card is a `task` conflict (`blocked && !identical`), every added card
is free of target collisions/claims/blocks, and no conflicting or blocked non-`operation`
record is copied. -/
theorem strict_mode_no_conflict_writes (inp : MergeInput C R)
    (hadmit : mergeAdmitted inp false = true) :
    (∀ r : Fin R, recDifferent inp r = false) ∧
    (∀ c : Fin C, hasCardConflict inp c = false) ∧
    (∀ c : Fin C, cardAdded inp c = true →
      inp.inSource c = true ∧ inp.inTarget c = false ∧
      inp.targetClaim c = false ∧ inp.targetBlocked c = false ∧
      finalBlocked inp c = false) ∧
    (∀ r : Fin R, recordActionOf inp r = 0 →
      recSame inp r = false ∧ recDifferent inp r = false ∧
      (inp.recIsOperation r = false → ∀ u ∈ inp.recOwners r, finalBlocked inp u = false)) := by
  unfold mergeAdmitted at hadmit
  rw [admitMerge_spec] at hadmit
  simp only [Bool.or_false, Bool.not_eq_true'] at hadmit
  unfold hasAnyConflict at hadmit
  rw [Bool.or_eq_false_iff] at hadmit
  obtain ⟨hNoRec, hNoCard⟩ := hadmit
  have hrec : ∀ r : Fin R, recDifferent inp r = false := by
    intro r
    cases hd : recDifferent inp r with
    | false => rfl
    | true =>
      have : (List.finRange R).any (recDifferent inp) = true :=
        List.any_eq_true.mpr ⟨r, List.mem_finRange r, hd⟩
      rw [this] at hNoRec; cases hNoRec
  have hcard : ∀ c : Fin C, hasCardConflict inp c = false := by
    intro c
    cases hc : hasCardConflict inp c with
    | false => rfl
    | true =>
      have : (List.finRange C).any (hasCardConflict inp) = true :=
        List.any_eq_true.mpr ⟨c, List.mem_finRange c, hc⟩
      rw [this] at hNoCard; cases hNoCard
  refine ⟨hrec, hcard, ?_, ?_⟩
  · intro c hadd
    unfold cardAdded cardActionOf at hadd
    rw [enumField_selectCard] at hadd
    simp only [Bool.and_eq_true, decide_eq_true_eq] at hadd
    obtain ⟨hsrc, hact⟩ := hadd
    cases hid : finalIdentical inp c with
    | true => simp [hid] at hact
    | false =>
      cases hblk : finalBlocked inp c with
      | true => simp [hid, hblk] at hact
      | false =>
        have hid0 : initIdentical inp c = false := by rw [← identical_preserved]; exact hid
        have hblk0 : initBlocked0 inp c = false := by
          cases hb0 : initBlocked0 inp c with
          | false => rfl
          | true => have := finalBlocked_ge_init inp c hb0; rw [this] at hblk; cases hblk
        unfold initIdentical at hid0; unfold initBlocked0 at hblk0
        rw [hsrc] at hid0 hblk0
        simp only [↓reduceIte, boolField_classifyCard_ident, boolField_classifyCard_blk] at hid0 hblk0
        cases ht : inp.inTarget c with
        | true =>
          simp only [ht, Bool.true_and, ↓reduceIte, Bool.not_eq_false'] at hid0 hblk0
          rw [hid0] at hblk0; cases hblk0
        | false =>
          simp only [ht, Bool.false_eq_true, ↓reduceIte, Bool.or_eq_false_iff] at hblk0
          exact ⟨hsrc, rfl, hblk0.1, hblk0.2, rfl⟩
  · intro r hcopy
    unfold recordActionOf at hcopy
    rw [enumField_selectRecord] at hcopy
    cases hs : recSame inp r with
    | true => simp [hs] at hcopy
    | false =>
      cases hd : recDifferent inp r with
      | true => simp [hs, hd] at hcopy
      | false =>
        refine ⟨rfl, rfl, ?_⟩
        intro hnop u hu
        cases hub : finalBlocked inp u with
        | false => rfl
        | true =>
          have hany : (inp.recOwners r).any (finalBlocked inp) = true :=
            List.any_eq_true.mpr ⟨u, hu, hub⟩
          simp [hs, hd, hnop, hany] at hcopy

/-- Even with `skipConflicts = true`, `identical` and `blocked` cards are never added
and have their `defaulted` text cleared, and all `same`, `different`, and
blocked-owner non-`operation` records are skipped. -/
theorem skip_mode_preserves_target_and_isolates_conflicts (inp : MergeInput C R) :
    (∀ c : Fin C, finalIdentical inp c = true →
      cardActionOf inp c = 0 ∧ cardKeepDefaulted inp c = false ∧ cardAdded inp c = false) ∧
    (∀ c : Fin C, finalIdentical inp c = false → finalBlocked inp c = true →
      cardActionOf inp c = 1 ∧ cardKeepDefaulted inp c = false ∧ cardAdded inp c = false) ∧
    (∀ c : Fin C, cardAdded inp c = true →
      inp.inSource c = true ∧ finalIdentical inp c = false ∧ finalBlocked inp c = false ∧
      inp.inTarget c = false ∧ inp.targetClaim c = false ∧ inp.targetBlocked c = false) ∧
    (∀ r : Fin R, (recSame inp r = true ∨ recDifferent inp r = true) → recordActionOf inp r = 1) ∧
    (∀ r : Fin R, inp.recIsOperation r = false →
      (∃ u ∈ inp.recOwners r, finalBlocked inp u = true) → recordActionOf inp r = 1) := by
  refine ⟨?_, ?_, ?_, ?_, ?_⟩
  · intro c hid
    simp [cardActionOf, cardKeepDefaulted, cardAdded, enumField_selectCard, boolField_keepDefaulted, hid]
  · intro c hid hblk
    simp [cardActionOf, cardKeepDefaulted, cardAdded, enumField_selectCard, boolField_keepDefaulted, hid, hblk]
  · intro c hadd
    unfold cardAdded cardActionOf at hadd
    rw [enumField_selectCard] at hadd
    simp only [Bool.and_eq_true, decide_eq_true_eq] at hadd
    obtain ⟨hsrc, hact⟩ := hadd
    cases hid : finalIdentical inp c with
    | true => simp [hid] at hact
    | false =>
      cases hblk : finalBlocked inp c with
      | true => simp [hid, hblk] at hact
      | false =>
        have hid0 : initIdentical inp c = false := by rw [← identical_preserved]; exact hid
        have hblk0 : initBlocked0 inp c = false := by
          cases hb0 : initBlocked0 inp c with
          | false => rfl
          | true => have := finalBlocked_ge_init inp c hb0; rw [this] at hblk; cases hblk
        unfold initIdentical at hid0; unfold initBlocked0 at hblk0
        rw [hsrc] at hid0 hblk0
        simp only [↓reduceIte, boolField_classifyCard_ident, boolField_classifyCard_blk] at hid0 hblk0
        cases ht : inp.inTarget c with
        | true =>
          simp only [ht, Bool.true_and, ↓reduceIte, Bool.not_eq_false'] at hid0 hblk0
          rw [hid0] at hblk0; cases hblk0
        | false =>
          simp only [ht, Bool.false_eq_true, ↓reduceIte, Bool.or_eq_false_iff] at hblk0
          exact ⟨hsrc, rfl, rfl, rfl, hblk0.1, hblk0.2⟩
  · intro r hsd
    unfold recordActionOf
    rw [enumField_selectRecord]
    rcases hsd with hs | hd
    · simp [hs]
    · simp [hd]
  · intro r hnop ⟨u, hu, hublk⟩
    exact shared_evidence_never_copied_with_blocked_owner inp r hnop u hu hublk

/-- Key boundary theorem: when an `identical` source card `u` owns a `different`
record `rDiff`, `u` retains BOTH `finalIdentical = true` AND `finalBlocked = true`:
it is NOT reported as a `task` conflict, it is selected as `existing` (not `skipped`),
it still transitively blocks any non-identical peer `v` sharing a non-`same`,
non-`operation` record `rShared`, and `rShared` is not copied. -/
theorem identical_with_different_record_semantics (inp : MergeInput C R)
    (u v : Fin C) (rDiff rShared : Fin R)
    (huSrc : inp.inSource u = true) (huTgt : inp.inTarget u = true) (huSame : inp.cardFilesSame u = true)
    (hrDiff : recDifferent inp rDiff = true) (huInDiff : u ∈ inp.recOwners rDiff)
    (hrShNotSame : recSame inp rShared = false) (hrShNotOp : inp.recIsOperation rShared = false)
    (huInSh : u ∈ inp.recOwners rShared) (hvInSh : v ∈ inp.recOwners rShared)
    (hvSrc : inp.inSource v = true) (hvNotIdent : finalIdentical inp v = false) :
    finalIdentical inp u = true ∧
    finalBlocked inp u = true ∧
    hasCardConflict inp u = false ∧
    cardActionOf inp u = 0 ∧
    finalBlocked inp v = true ∧
    recordActionOf inp rShared = 1 := by
  have huIdent : finalIdentical inp u = true := by
    rw [identical_preserved]
    unfold initIdentical
    simp [huSrc, huTgt, huSame, boolField_classifyCard_ident]
  have huBlk : finalBlocked inp u = true :=
    finalBlocked_ge_different_owner inp rDiff u hrDiff huInDiff huSrc
  have huNoTaskConf : hasCardConflict inp u = false := by
    unfold hasCardConflict; rw [boolField_cardConflict]; simp [huIdent]
  have huExisting : cardActionOf inp u = 0 := by
    unfold cardActionOf; rw [enumField_selectCard]; simp [huIdent]
  have hvBlk : finalBlocked inp v = true := by
    rcases closure_fixedpoint_complete inp rShared u v hrShNotSame hrShNotOp huInSh hvInSh huBlk hvSrc with h | h
    · exact h
    · rw [hvNotIdent] at h; cases h
  have hrSkip : recordActionOf inp rShared = 1 :=
    shared_evidence_never_copied_with_blocked_owner inp rShared hrShNotOp u huInSh huBlk
  exact ⟨huIdent, huBlk, huNoTaskConf, huExisting, hvBlk, hrSkip⟩

/-! ## Negative controls (Lean side) -/

private def negClosureInput : MergeInput 2 1 where
  inSource := fun _ => true
  inTarget := fun c => c.val == 0
  cardFilesSame := fun _ => false
  targetClaim := fun _ => false
  targetBlocked := fun _ => false
  recInTarget := fun _ => false
  recFilesSame := fun _ => false
  recIsOperation := fun _ => false
  recOwners := fun _ => [⟨0, by decide⟩, ⟨1, by decide⟩]

/-- Without `propagateShared` closure (stopping at `directState`), card 1 would stay
unblocked despite sharing a non-`same`, non-`operation` record with blocked card 0;
with `finalBlocked`, card 1 is blocked. -/
theorem neg_ctrl_no_closure_misses_transitive_block :
    (directState negClosureInput).2 ⟨0, by decide⟩ = true ∧
    (directState negClosureInput).2 ⟨1, by decide⟩ = false ∧
    finalBlocked negClosureInput ⟨1, by decide⟩ = true := by
  decide

/-- Relaxing `admitMerge` to ignore `hasConflicts` when `skipConflicts = false`
would admit `negClosureInput` despite conflicts; the real kernel refuses it. -/
theorem neg_ctrl_relax_skipConflicts_admits_conflict :
    hasAnyConflict negClosureInput = true ∧
    mergeAdmitted negClosureInput false = false ∧
    mergeAdmitted negClosureInput true = true := by
  decide

private def negOpInput : MergeInput 2 1 where
  inSource := fun _ => true
  inTarget := fun c => c.val == 0
  cardFilesSame := fun _ => false
  targetClaim := fun _ => false
  targetBlocked := fun _ => false
  recInTarget := fun _ => false
  recFilesSame := fun _ => false
  recIsOperation := fun _ => true
  recOwners := fun _ => [⟨0, by decide⟩, ⟨1, by decide⟩]

/-- An `operation` record shared with a blocked card does NOT propagate blocking
to peer card 1, whereas a non-`operation` record (`negClosureInput`) DOES. -/
theorem neg_ctrl_operation_does_not_propagate :
    finalBlocked negOpInput ⟨0, by decide⟩ = true ∧
    finalBlocked negOpInput ⟨1, by decide⟩ = false ∧
    finalBlocked negClosureInput ⟨1, by decide⟩ = true := by
  decide

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``checkRecordLayout_spec,
  ``chooseImportMode_spec,
  ``classifyCard_spec,
  ``classifyRecord_spec,
  ``propagateDirectConflict_spec,
  ``propagateShared_spec,
  ``cardConflict_spec,
  ``admitMerge_spec,
  ``selectCard_spec,
  ``selectRecord_spec,
  ``identical_preserved,
  ``directState_preserves_initBlocked,
  ``directState_blocks_different_owner,
  ``closure_step_inflationary,
  ``closure_step_monotone,
  ``closure_terminates_in_n_steps,
  ``closure_fixedpoint_complete,
  ``directStateWith_eq_directState,
  ``closure_arbitrary_schedule_confluence,
  ``shared_evidence_never_copied_with_blocked_owner,
  ``strict_mode_no_conflict_writes,
  ``skip_mode_preserves_target_and_isolates_conflicts,
  ``identical_with_different_record_semantics,
  ``neg_ctrl_no_closure_misses_transitive_block,
  ``neg_ctrl_relax_skipConflicts_admits_conflict,
  ``neg_ctrl_operation_does_not_propagate
]

end KanderFormal.Proofs.BoardImport
