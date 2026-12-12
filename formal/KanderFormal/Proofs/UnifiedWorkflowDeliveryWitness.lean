import KanderFormal.Proofs.UnifiedWorkflowModel
import KanderFormal.Proofs.MultiTakeoverWitnesses

namespace KanderFormal.Proofs.UnifiedWorkflow
open MultiTakeoverModel MultiTakeoverProgress WorkflowProgress

/-- Until the first confirmed execution, monotone history and the slot invariant
rule out a done member at every intermediate state. -/
private theorem before_commits {a b : MultiState} (inv : MultiInv a)
    (p : Path MultiTakeoverStep a b) (empty : ∀ g, b.committedExecs g = none) :
    Path BeforeFinish a b := by
  induction p with
  | nil => exact .nil _
  | cons step rest ih =>
    have next := MultiTakeoverProgress.step_preserves_inv step inv
    have hist := (multi_takeover_authority_safety next rest).2.2.2.2.1
    refine .cons ⟨step, ?_⟩ (ih next empty)
    intro m hm done
    have props := next.membersValid m hm
    cases hg : m.goal with
    | cancel => exact (props.cancelProps hg done).elim
    | deliver =>
      obtain ⟨_, _, _, _, _, rg, ce, hr⟩ := (props.deliverProps hg).2 done
      have h := hist rg ce hr.2.1
      rw [empty] at h
      cases h

private theorem no_done_path {a b : MultiState}
    (p : Path (fun x y => MultiTakeoverStep x y ∧ ∀ m ∈ y.members, m.card.col ≠ 4) a b) :
    Path BeforeFinish a b := by
  induction p with
  | nil => exact .nil _
  | cons step _ ih => exact .cons ⟨step.1, fun m hm h => (step.2 m hm h).elim⟩ ih

/-- Split the actual competing pushes at the receipt boundary so residual
records can be inserted before any member finishes. -/
theorem confirmed_then_finish :
    ∃ s t, Path BeforeFinish (initialState witnessBounds goals4 1) s ∧
      MultiTakeoverDeliveryConfirmed s ∧ Path MultiTakeoverStep s t ∧
      Path MultiTakeoverStep (initialState witnessBounds goals4 1) t ∧ multiOutcomes t = some goals4 ∧
      3 ≤ t.coord.gen ∧ 4 ≤ t.target.gen ∧
      (t.committedExecs 3).isSome ∧ (t.committedExecs 4).isSome ∧
      t.remote.ref = 1 ∧ t.remote.advances = 1 := by
  obtain ⟨s, p3, _, norm, _, cg, tg, c3, c4, remote, path, receipts⟩ := w4_phase3
  have p := w4_s8a_reachable.append p3
  have inv := path_preserves_inv p (initialState_inv _ _ _)
  have before := before_commits (initialState_inv _ _ _) w4_s8a_reachable (fun _ => rfl)
  have confirmed : MultiTakeoverDeliveryConfirmed s := by
    constructor
    · intro m hm hg
      obtain ⟨_, ce, hr, gen⟩ := receipts m hm hg
      exact ⟨4, ce, hr.2.1, gen, by rw [remote]; decide⟩
    · intro m hm hg
      have hn := norm m hm
      simp only [SlotNormalized, hg] at hn
      exact hn.2.2.2.2
  have ready : ∀ i m, i < s.members.length → s.members[i]? = some m → SlotWrapReady s m := by
    intro i m _ get
    have hm := List.mem_of_getElem? get
    have hn := norm m hm
    cases hg : m.goal <;> simp only [SlotNormalized, SlotWrapReady, hg] at hn ⊢
    · obtain ⟨not4, ce, hr, _⟩ := receipts m hm hg
      rcases hn with h4 | ⟨col, _, held, st, _, gen, _, _, _, _, _, free, room, epoch⟩
      · exact (not4 h4.1).elim
      exact .inr ⟨col, held, st, gen, free, room, epoch, 4, ce, hr⟩
    · exact hn
  obtain ⟨t, fin, out, rem, hist⟩ := finish_ready s inv ready
  have mono := multi_takeover_authority_safety inv fin
  have goalsEq : MultiTakeoverModel.goals s = goals4 :=
    (multi_takeover_preserves_intent p).1.symm.trans (by decide)
  rw [goalsEq] at out
  refine ⟨s, t, before.append (no_done_path path), confirmed, fin, p.append fin, out,
    cg ▸ mono.1, tg ▸ mono.2.1, ?_, ?_, ?_, ?_⟩
  · rwa [hist]
  · rwa [hist]
  · rw [rem, remote]
  · rw [rem, remote]

end KanderFormal.Proofs.UnifiedWorkflow
