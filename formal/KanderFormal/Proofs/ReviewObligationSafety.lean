import KanderFormal.Proofs.ReviewObligationRel

namespace KanderFormal.Proofs.ReviewObligation

section
variable {nr b : Nat} {st : St} {o : Obs}

theorem mem_debtsFor {nr' : Nat} {k : DebtKind} {s c : Nat} {g : Nat → Bool} {d : Debt} :
    d ∈ debtsFor nr' k s c g ↔ d.kind = k ∧ d.role < nr' ∧ g d.role = true ∧ d.since = s ∧ d.cycle = c := by
  simp only [debtsFor, List.mem_filterMap, List.mem_range]
  constructor
  · rintro ⟨r, hr, h⟩
    split at h
    · cases h; rename_i hg; exact ⟨rfl, hr, hg, rfl, rfl⟩
    · cases h
  · rintro ⟨h1, h2, h3, h4, h5⟩
    exact ⟨d.role, h2, by simp [h3]; cases d; simp_all⟩

theorem anyRole_debtsFor {nr' : Nat} {k : DebtKind} {s c : Nat} {g : Nat → Bool} {r : Nat} :
    ((debtsFor nr' k s c g).any fun d => d.kind == .recovery && d.role == r) =
      (decide (k = .recovery) && decide (r < nr') && g r) := by
  apply Bool.eq_iff_iff.mpr
  simp only [List.any_eq_true, mem_debtsFor, Bool.and_eq_true, beq_iff_eq, decide_eq_true_eq]
  constructor
  · rintro ⟨d, ⟨h1, h2, h3, -⟩, h5, rfl⟩; exact ⟨⟨h1 ▸ h5, h2⟩, h3⟩
  · rintro ⟨⟨h1, h2⟩, h3⟩; exact ⟨⟨k, r, s, c⟩, ⟨rfl, h2, h3, rfl, rfl⟩, h1, rfl⟩

theorem resetRole_eq (R : Rel nr st o) (hw : WF b st) {r : Nat} (hr : r < nr) : resetRoleS st r = resetRoles o r := by
  simp only [resetRoleS, resetRoles, anyReq_iff_live R hr, R.dropped r hr, Bool.or_assoc]
  congr 1
  have h := hw.recKind
  rcases (show st.recKind = 0 ∨ st.recKind = 1 ∨ st.recKind = 2 by omega) with h0 | h1 | h2
  · have hn : o.npRecord = false := by
      cases hh : o.npRecord
      · rfl
      · have := R.np.mpr hh; omega
    simp [hn, (R.rec0 h0 r hr).1, (R.rec0 h0 r hr).2]
  · simp [R.np.mp h1, R.npRoles h1 r hr]
  · have hn : o.npRecord = false := by
      cases hh : o.npRecord
      · rfl
      · have := R.np.mpr hh; omega
    simp [hn, R.recRoles h2 r hr]

theorem keeps_eq (R : Rel nr st o) (hw : WF b st) :
    noneOf nr (resetRoleS st) = !((List.range nr).any (resetRoles o)) := by
  apply Bool.eq_iff_iff.mpr
  simp only [noneOf, decide_eq_true_eq, Bool.not_eq_true', List.any_eq_false, List.mem_range]
  exact ⟨fun h r hr => by rw [← resetRole_eq R hw hr]; simp [h r hr],
    fun h r hr => by rw [resetRole_eq R hw hr]; simpa using h r hr⟩

theorem cur_reset (R : Rel nr st o) {i : Nat} (h : i < o.batches.length) {r : Nat} :
    fillFn st.cur 0 (fun _ => false) i r =
      (o.batches[i].closed && decide (o.batches[i].closedCycle = o.cycle + 1) && o.batches[i].conc r) := by
  have := R.cycles _ (List.getElem_mem h)
  simp [fillFn, show o.batches[i].closedCycle ≠ o.cycle + 1 by omega]

theorem rel_reset (R : Rel nr st o) (hw : WF b st) : Rel nr (post nr st .reset) (observe nr o .reset) := by
  have hk := keeps_eq R hw
  have hpl := R.planned
  cases hp : o.planned
  · have hstp : st.planned = false := by rw [hpl, hp]
    have hnd : o.debts = [] := by
      cases hd : o.debts
      · rfl
      · have := R.debtPlanned (by simp [hd]); simp [hp] at this
    simp only [post, resetS, observe, hp, hstp, resetKeepsS, Bool.not_false, Bool.false_and, Bool.false_eq_true,
      ite_true, ite_false]
    exact { R with
      planned := by simp
      bound := rfl
      cur := fun i h _ _ => cur_reset R h
      cycles := fun x hx => Nat.le_succ_of_le (R.cycles x hx)
      np := by simp
      npRoles := fun _ _ _ => rfl
      npReleased := fun _ => rfl
      recRoles := fun h => by simp at h
      rec0 := fun h => by simp at h
      npNoDebt := fun _ r => by simp [recDebtRole, hnd]
      recDebt := by simp [hnd]
      dropDebt := by simp [hnd]
      debtRoles := by simp [hnd]
      debtSince := by simp [hnd]
      debtPlanned := by simp [hnd]
      added := fun x hx => ⟨Nat.le_succ_of_le (R.added x hx).1, (R.added x hx).2⟩
      debtCycle := by simp [hnd]
      debtAdded := by simp [hnd] }
  · have hst : st.planned = true := by rw [hpl, hp]
    cases ha : (List.range nr).any (resetRoles o)
    · have hkp : resetKeepsS nr st = true := by simp [resetKeepsS, hst, hk, ha]
      simp only [post, resetS, observe, hp, hst, hkp, ha, Bool.not_true, Bool.false_eq_true, ite_false, ite_true]
      exact { R with
        planned := by simp
        bound := rfl
        cur := fun i h _ _ => cur_reset R h
        cycles := fun x hx => Nat.le_succ_of_le (R.cycles x hx)
        debtPlanned := fun _ => rfl
        added := fun x hx => ⟨Nat.le_succ_of_le (R.added x hx).1, (R.added x hx).2⟩
        debtCycle := fun d hd => Nat.le_succ_of_le (R.debtCycle d hd) }
    · have hkp : resetKeepsS nr st = false := by simp [resetKeepsS, hst, hk, ha]
      simp only [post, resetS, observe, hp, hst, hkp, ha, Bool.not_true, Bool.false_eq_true, ite_false, ite_true]
      have hrd : ∀ r, r < nr → recDebtRole o r = true → resetRoles o r = true := by
        intro r hr h
        cases hn : o.npRecord
        · simp [resetRoles, hn, h]
        · rw [R.npNoDebt hn r] at h; cases h
      exact { R with
        planned := by simp
        bound := rfl
        cur := fun i h _ _ => cur_reset R h
        cycles := fun x hx => Nat.le_succ_of_le (R.cycles x hx)
        np := by simp
        npRoles := fun h => by simp at h
        npReleased := fun h => by simp at h
        recRoles := fun _ r hr => by
          have h1 := hrd r hr
          simp only [recDebtRole, List.any_append, anyRole_debtsFor] at h1 ⊢
          rw [resetRole_eq R hw hr]
          cases h2 : o.debts.any (fun d => d.kind == .recovery && d.role == r) <;> simp_all
        rec0 := fun h => by simp at h
        npNoDebt := fun h => by simp at h
        recDebt := fun d hd _ => by
          rcases List.mem_append.mp hd with hd | hd
          · have h1 := posOf_le_length o.batches d.since; have h2 := R.count
            exact ⟨rfl, by simp only; omega⟩
          · obtain ⟨-, -, -, hs, -⟩ := mem_debtsFor.mp hd; have h2 := R.count
            exact ⟨rfl, by simp only; rw [hs, posOf_all R.ids]; omega⟩
        dropDebt := fun d hd hk' => by
          rcases List.mem_append.mp hd with hd | hd
          · exact R.dropDebt d hd hk'
          · rw [(mem_debtsFor.mp hd).1] at hk'; cases hk'
        debtRoles := fun d hd => by
          rcases List.mem_append.mp hd with hd | hd
          · exact R.debtRoles d hd
          · exact (mem_debtsFor.mp hd).2.1
        debtSince := fun d hd => by
          rcases List.mem_append.mp hd with hd | hd
          · exact R.debtSince d hd
          · exact Nat.le_of_eq (mem_debtsFor.mp hd).2.2.2.1
        debtPlanned := fun _ => rfl
        added := fun x hx => ⟨Nat.le_succ_of_le (R.added x hx).1, (R.added x hx).2⟩
        debtCycle := fun d hd => by
          rcases List.mem_append.mp hd with hd | hd
          · exact Nat.le_succ_of_le (R.debtCycle d hd)
          · exact Nat.le_of_eq (mem_debtsFor.mp hd).2.2.2.2
        debtAdded := fun d hd x hx hs => by
          rcases List.mem_append.mp hd with hd | hd
          · exact R.debtAdded d hd x hx hs
          · have := (mem_debtsFor.mp hd).2.2.2.1; have := R.ids x hx; omega }

theorem anyFrom_drop (R : Rel nr st o) {k : Nat} {g : Nat → Bool} {p : OBatch → Bool}
    (hgp : ∀ i (h : i < o.batches.length), g i = p o.batches[i]) :
    anyFrom st k g = (o.batches.drop k).any p := by
  apply Bool.eq_iff_iff.mpr
  rw [anyFrom_iff, List.any_eq_true]
  constructor
  · rintro ⟨i, hk, hi, h⟩
    rw [R.count] at hi
    refine ⟨o.batches[i], ?_, by rwa [← hgp i hi]⟩
    rw [List.mem_iff_getElem]
    exact ⟨i - k, by simp; omega, by simp [List.getElem_drop, show k + (i - k) = i by omega]⟩
  · rintro ⟨x, hx, h⟩
    obtain ⟨j, hj, rfl⟩ := List.getElem_of_mem hx
    simp only [List.length_drop] at hj
    simp only [List.getElem_drop] at h
    exact ⟨k + j, Nat.le_add_right _ _, by rw [R.count]; omega, by rw [hgp _ (by omega)]; exact h⟩

theorem memReq_eq (R : Rel nr st o) {k r : Nat} (hr : r < nr) : memReq st k r = tailMemberReq o k r :=
  anyFrom_drop R fun i h => by simp [R.has i h, R.req i h r hr]

theorem tailReq_eq (R : Rel nr st o) {k r : Nat} (hr : r < nr) : anyReq st k r = tailReq o k r :=
  anyFrom_drop R fun i h => by simp [R.req i h r hr]

theorem firstOpen_rel (R : Rel nr st o) :
    (∃ k, ∃ hk : k < o.batches.length, firstOpenId o = some o.batches[k].id ∧ firstOpen st = k) ∨
      (firstOpenId o = none ∧ firstOpen st = st.count) := by
  have hg : ∀ i (h : i < o.batches.length), (st.has i && !st.closed i) = (o.batches[i].has && !o.batches[i].closed) :=
    fun i h => by rw [R.has i h, R.closed i h]
  cases hf : o.batches.find? (fun x => x.has && !x.closed) with
  | none =>
    right
    refine ⟨by simp [firstOpenId, hf], ?_⟩
    have hall := List.find?_eq_none.mp hf
    simp only [firstOpen]
    rw [List.find?_eq_none.mpr]
    · rfl
    · intro i hi
      obtain ⟨_, h2⟩ := mem_indexRange.mp hi
      rw [R.count] at h2; rw [hg i h2]
      exact hall _ (List.getElem_mem h2)
  | some x =>
    left
    obtain ⟨hx, k, hk, rfl, hbefore⟩ := List.find?_eq_some_iff_getElem.mp hf
    refine ⟨k, hk, by simp [firstOpenId, hf], ?_⟩
    simp only [firstOpen]
    have : (indexRange 0 st.count).find? (fun i => st.has i && !st.closed i) = some k := by
      rw [List.find?_eq_some_iff_getElem]
      refine ⟨by rw [hg k hk]; exact hx, k, by simp [indexRange, R.count]; omega, by simp [indexRange], ?_⟩
      intro j hj
      have hjl : j < o.batches.length := by omega
      simp only [indexRange, List.getElem_range', Nat.zero_add, Nat.one_mul]
      rw [hg j hjl]
      exact hbefore j hj
    rw [this]; rfl

theorem rel_rebind (R : Rel nr st o) :
    Rel nr (post nr st .rebind) (observe nr o .rebind) := by
  have hasg : assignedS st = o.batches.any (·.has) := by
    have := anyFrom_drop R (k := 0) (g := st.has) (p := (·.has)) fun i h => R.has i h
    simpa [assignedS] using this
  exact { R with
    bound := rfl
    cyc := fun s hs => by
      simp only [observe, post, rebindS] at hs ⊢
      cases ha : o.batches.any (·.has)
      · rw [ha] at hs
        simp only [Bool.false_eq_true, ite_false] at hs
        obtain ⟨h1, h2, h3⟩ := R.cyc s hs
        simp [hasg, ha, h1, h2, h3]
      · rw [ha] at hs
        simp only [ite_true, Option.some.injEq] at hs
        subst hs
        refine ⟨by simp [hasg, ha], ?_, ?_⟩
        · simp only [hasg, ha, ite_true]
          rcases firstOpen_rel R with ⟨k, hk, h1, h2⟩ | ⟨h1, h2⟩
          · rw [h1, h2]; exact posOf_at R.sorted hk
          · rw [h1, h2, R.count]; simp [posOf_all R.ids]
        · rcases firstOpen_rel R with ⟨k, hk, h1, -⟩ | ⟨h1, -⟩
          · rw [h1]; exact Nat.le_of_lt (R.ids _ (List.getElem_mem hk))
          · rw [h1]; exact Nat.le_refl _ }

theorem rel_drop {k : Nat} {d : Bool} (R : Rel nr st o) (hg : Guard nr b st (.drop k d)) :
    Rel nr (post nr st (.drop k d)) (observe nr o (.drop k d)) := by
  obtain ⟨hpl, -, hk, -⟩ := hg
  have hc := R.count
  have hkl : k < o.batches.length := by omega
  have htake : ∀ s, posOf (o.batches.take k) s ≤ posOf o.batches s ∧ posOf (o.batches.take k) s ≤ k :=
    fun _ => ⟨posOf_take_le, posOf_take_le_k⟩
  have hdone := R.done
  exact { R with
    count := by simp [post, dropS, observe]; omega
    has := fun i h => by
      simp only [observe, List.length_take] at h
      simp [post, dropS, observe, fillFn, show ¬ k ≤ i by omega, R.has i (by omega)]
    req := fun i h r hr => by
      simp only [observe, List.length_take] at h
      simp [post, dropS, observe, fillFn, show ¬ k ≤ i by omega, R.req i (by omega) r hr]
    closed := fun i h => by
      simp only [observe, List.length_take] at h
      simp [post, dropS, observe, fillFn, show ¬ k ≤ i by omega, R.closed i (by omega)]
    cur := fun i h r hr => by
      simp only [observe, List.length_take] at h
      simp [post, dropS, observe, fillFn, show ¬ k ≤ i by omega, R.cur i (by omega) r hr]
    sorted := fun i j hi hj hij => by
      simp only [observe, List.length_take] at hi hj
      simp only [observe, List.getElem_take]
      exact R.sorted i j _ _ hij
    ids := fun x hx => R.ids x (List.mem_of_mem_take hx)
    cycles := fun x hx => R.cycles x (List.mem_of_mem_take hx)
    dropped := fun r hr => by simp [post, dropS, observe, R.dropped r hr, memReq_eq R hr]
    npRoles := fun h r hr => by
      simp only [post, dropS] at h ⊢
      have hn := R.np.mp h
      simp [observe, h, hn, R.npRoles h r hr, tailReq_eq R hr]
    recRoles := fun h r hr => by
      simp only [post, dropS] at h ⊢
      have h1 : decide (st.recKind = 1) = false := by simp; omega
      simp only [h1, Bool.false_eq_true, ite_false]
      rw [R.recRoles h r hr]
      simp only [observe, recDebtRole]
      split <;> simp [List.any_append, anyRole_debtsFor]
    rec0 := fun h r hr => by
      simp only [post, dropS] at h ⊢
      obtain ⟨h1, h2⟩ := R.rec0 h r hr
      refine ⟨by simp [h, h1], ?_⟩
      simp only [observe, recDebtRole] at h2 ⊢
      split <;> simp [List.any_append, anyRole_debtsFor, h2]
    npNoDebt := fun h r => by
      have h2 := R.npNoDebt h r
      simp only [observe, recDebtRole] at h2 h ⊢
      split <;> simp [List.any_append, anyRole_debtsFor, h2]
    recDebt := fun e he hke => by
      have he' : e ∈ o.debts := by
        simp only [observe] at he
        split at he
        · rcases List.mem_append.mp he with he | he
          · exact he
          · rw [(mem_debtsFor.mp he).1] at hke; cases hke
        · exact he
      obtain ⟨h1, h2⟩ := R.recDebt e he' hke
      refine ⟨by simp [post, dropS, h1], ?_⟩
      obtain ⟨t1, t2⟩ := htake e.since
      show posOf (o.batches.take k) e.since ≤ (dropS st k d).recFloor
      simp only [dropS, h1, decide_true, Bool.true_and]
      split <;> omega
    dropDebt := fun e he hke => by
      simp only [observe] at he
      split at he
      · rename_i htk
        rcases List.mem_append.mp he with he | he
        · obtain ⟨h1, h2⟩ := R.dropDebt e he hke
          obtain ⟨t1, t2⟩ := htake e.since
          refine ⟨by simp [post, dropS, h1], ?_⟩
          show posOf (o.batches.take k) e.since ≤ (dropS st k d).dropFloor e.role
          simp only [dropS]
          split <;> (try split) <;> omega
        · obtain ⟨-, hr, hm, hs, -⟩ := mem_debtsFor.mp he
          have hmr : memReq st k e.role = true := by rw [memReq_eq R hr]; exact hm
          have ht : dropTakesS st d = true := by
            simp only [Bool.and_eq_true, Bool.not_eq_true'] at htk
            simp [dropTakesS, htk.1, hdone, htk.2]
          refine ⟨by simp [post, dropS, ht, hmr], ?_⟩
          show posOf (o.batches.take k) e.since ≤ (dropS st k d).dropFloor e.role
          simp only [dropS, ht, hmr, Bool.and_self, ite_true]
          exact posOf_take_le_k
      · obtain ⟨h1, h2⟩ := R.dropDebt e he hke
        obtain ⟨t1, t2⟩ := htake e.since
        refine ⟨by simp [post, dropS, h1], ?_⟩
        show posOf (o.batches.take k) e.since ≤ (dropS st k d).dropFloor e.role
        simp only [dropS]
        split <;> (try split) <;> omega
    debtRoles := fun e he => by
      simp only [observe] at he
      split at he
      · rcases List.mem_append.mp he with he | he
        · exact R.debtRoles e he
        · exact (mem_debtsFor.mp he).2.1
      · exact R.debtRoles e he
    debtSince := fun e he => by
      simp only [observe] at he
      split at he
      · rcases List.mem_append.mp he with he | he
        · exact R.debtSince e he
        · exact Nat.le_of_eq (mem_debtsFor.mp he).2.2.2.1
      · exact R.debtSince e he
    debtPlanned := fun _ => by simp only [observe]; rw [← R.planned]; exact hpl
    cyc := fun s hs => by
      obtain ⟨h1, h2, h3⟩ := R.cyc s hs
      obtain ⟨t1, t2⟩ := htake s
      refine ⟨h1, ?_, h3⟩
      show posOf (o.batches.take k) s ≤ (dropS st k d).cycFrom
      simp only [dropS]
      split <;> omega
    covered := fun x hx => R.covered x (List.mem_of_mem_take hx)
    added := fun x hx => R.added x (List.mem_of_mem_take hx)
    debtCycle := fun e he => by
      simp only [observe] at he
      split at he
      · rcases List.mem_append.mp he with he | he
        · exact R.debtCycle e he
        · exact Nat.le_of_eq (mem_debtsFor.mp he).2.2.2.2
      · exact R.debtCycle e he
    debtAdded := fun e he x hx hs => by
      have hx' := List.mem_of_mem_take hx
      simp only [observe] at he
      split at he
      · rcases List.mem_append.mp he with he | he
        · exact R.debtAdded e he x hx' hs
        · have := (mem_debtsFor.mp he).2.2.2.1; have := R.ids x hx'; omega
      · exact R.debtAdded e he x hx' hs }

theorem wf_post {e : Ev} (hw : WF b st) (hg : Guard nr b st e) : WF b (post nr st e) := by
  obtain ⟨w1, w2, w3, w4, w5⟩ := hw
  cases e with
  | create => exact ⟨w1, w2, w3, w4, w5⟩
  | addBatch m rs => exact ⟨hg.2.1, w2, w3, w4, w5⟩
  | close k cs => exact ⟨w1, w2, w3, w4, w5⟩
  | newCycle => exact ⟨w1, w2, w3, w4, w5⟩
  | reset =>
    refine ⟨w1, w2, w3, ?_, ?_⟩ <;> simp only [post, resetS] <;> split <;> (try split) <;> omega
  | rebind =>
    refine ⟨w1, ?_, w3, w4, w5⟩
    simp only [post, rebindS]
    split
    · simp only [firstOpen]
      cases hf : (indexRange 0 st.count).find? (fun i => st.has i && !st.closed i) with
      | none => exact w1
      | some r => have := (find?_indexRange_some hf).2.1; simp only [Option.getD_some]; omega
    · exact w2
  | drop k d =>
    obtain ⟨-, -, hk, -⟩ := hg
    refine ⟨?_, ?_, fun r => ?_, w4, ?_⟩ <;> simp only [post, dropS] <;> (try split) <;> (try split) <;>
      first | omega | exact w3 r | (have := w3 r; omega)
  | dropTakes d => exact ⟨w1, w2, w3, w4, w5⟩
  | releaseDrop => exact ⟨w1, w2, fun r => by simp [post, releaseDropS, fillFn], w4, w5⟩
  | releaseRecovery => exact ⟨w1, w2, w3, w4, w5⟩
  | done c => exact ⟨w1, w2, w3, w4, w5⟩

theorem rel_post {e : Ev} (R : Rel nr st o) (hw : WF b st) (hg : Guard nr b st e) :
    Rel nr (post nr st e) (observe nr o e) := by
  cases e with
  | create => exact rel_create R
  | addBatch m rs => exact rel_addBatch R
  | close k cs => exact rel_close R hg
  | newCycle => exact rel_newCycle R
  | reset => exact rel_reset R hw
  | rebind => exact rel_rebind R
  | drop k d => exact rel_drop R hg
  | dropTakes d => exact R
  | releaseDrop => exact rel_releaseDrop R
  | releaseRecovery => exact rel_releaseRecovery R
  | done c => exact rel_done R

end

theorem accepts_rel {nr b : Nat} {h : List Ev} {st : St} (ha : Accepts nr b h st) :
    Rel nr st (obsOf nr h) ∧ WF b st := by
  induction ha with
  | nil => exact ⟨rel_init nr, wf_init b⟩
  | snoc e _ hg ih =>
    rw [obsOf_snoc]
    exact ⟨rel_post ih.1 ih.2 hg, wf_post ih.2 hg⟩

end KanderFormal.Proofs.ReviewObligation
