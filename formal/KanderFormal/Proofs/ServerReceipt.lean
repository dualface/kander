import KanderFormal.Proofs.ServerReceiptStepsA
import KanderFormal.Proofs.ServerReceiptStepsB

/-! Safety invariant, `SafetyCert`, and core safety theorems for
`Machines.ServerReceipt` (E6).

Trusted computing base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by differential vector replay (`depth >= 4`) and source SHA-256 checks in
   `scripts/formal-check.sh`.
3. Single-project mutex serialization (`p.lockBoard`), atomic JSON replacement
   (`writeJSON`), SHA-256 collision resistance for receipt keys/scopes/digests,
   and accurate shell callbacks (`RequireNoPendingFor`, `applied`,
   `requirePublishedConfirmation`). -/
namespace KanderFormal.Proofs.ServerReceipt

open KanderFormal KanderFormal.Machines.ServerReceipt KanderFormal.Proofs.Scalar

/-! ## Inductive safety invariant and `SafetyCert` -/

structure Props (x : RS) : Prop where
  scopedNeverOverwritten : x.slotMode = 0 → x.slotOverwritten = false
  emptyNeverOverwritten : x.slotStatus = 0 → x.slotOverwritten = false
  liveNoLegacy : x.slotMode = 1 → x.legacyActive = false
  preOverwriteCount : x.slotOverwritten = false →
    x.commitCount = (if x.domainCommitted then 1 else 0) ∧ x.postCommitRuns = 0
  needCheckPendingUncommitted : x.phase = 3 → x.domainCommitted = false
  emptyUncommitted : x.slotStatus = 0 → x.legacyActive = false →
    x.domainCommitted = false ∧ x.hasPreparedServiceTx = false
  needCheckNewClean : x.phase = 4 →
    (x.slotMode = 0 → x.slotStatus = 0 ∧ x.legacyActive = false ∧ x.domainCommitted = false) ∧
    (x.slotMode = 1 → x.slotStatus = 0 → x.domainCommitted = false)
  needSlotTxClean : x.phase = 5 →
    x.slotMode = 1 ∧ (x.slotStatus = 0 → x.domainCommitted = false)
  pendingPhaseBacked : (x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3) →
    x.slotStatus = 1 ∨ x.legacyActive = true
  preparedBlocksProgress : x.hasPreparedServiceTx = true →
    x.phase ≠ 2 ∧ x.phase ≠ 3 ∧ x.phase ≠ 6 ∧
    x.committedDone = false ∧ x.domainCommitted = false ∧
    (x.slotStatus = 1 ∨ x.legacyActive = true)
  committedIsDone : x.committedDone = true → x.slotStatus = 2
  pendingSchemaCurrent : x.slotStatus = 1 → x.slotSchemaCurrent = true
  runningAction : x.phase = 6 → x.lastAction = 13 ∨ x.lastAction = 14
  runDomainUncommitted : x.phase = 6 → x.lastAction = 14 → x.committedDone = false →
    x.domainCommitted = false
  runningBacked : x.phase = 6 → x.committedDone = false →
    x.slotStatus = 1 ∨ x.legacyActive = true

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, ?_⟩
  intro x hx
  have h0 : x = initRS := enc_inj (hx.symm.trans (initial_eq_enc p))
  subst h0
  exact {
    scopedNeverOverwritten := by simp [initRS]
    emptyNeverOverwritten := by simp [initRS]
    liveNoLegacy := by simp [initRS]
    preOverwriteCount := by simp [initRS]
    needCheckPendingUncommitted := by simp [initRS]
    emptyUncommitted := by simp [initRS]
    needCheckNewClean := by simp [initRS]
    needSlotTxClean := by simp [initRS]
    pendingPhaseBacked := by simp [initRS]
    preparedBlocksProgress := by simp [initRS]
    committedIsDone := by simp [initRS]
    pendingSchemaCurrent := by simp [initRS]
    runningAction := by simp [initRS]
    runDomainUncommitted := by simp [initRS]
    runningBacked := by simp [initRS]
  }

private theorem props_lookup {p : Params} {x : RS} (P : Props x) (hb : Bounds p x)
    {mode : Nat} {kv skm : Bool} {ls : Nat} {lm odm inew sc c200 cp : Bool}
    (hg : mode < 2 ∧ ls < 3 ∧ x.phase = 0 ∧ ((x.slotStatus = 0 ∧ x.legacyActive = false) ∨ x.slotMode = mode)) :
    Props (nextLookup x mode kv skm ls lm odm inew sc c200 cp) := by
  rcases hg with ⟨hm, hls, hp0, hmode⟩
  have hstat : x.slotStatus = 0 ∨ x.slotStatus = 1 ∨ x.slotStatus = 2 := by have := hb.status; omega
  cases kv
  · simp only [nextLookup, Bool.false_eq_true, ↓reduceIte, Bool.not_false, Bool.false_and]
    exact {
      scopedNeverOverwritten := P.scopedNeverOverwritten
      emptyNeverOverwritten := P.emptyNeverOverwritten
      liveNoLegacy := P.liveNoLegacy
      preOverwriteCount := P.preOverwriteCount
      needCheckPendingUncommitted := by simp
      emptyUncommitted := P.emptyUncommitted
      needCheckNewClean := by simp
      needSlotTxClean := by simp
      pendingPhaseBacked := by simp
      preparedBlocksProgress := fun h => by
        obtain ⟨_, _, _, h1, h2, h3⟩ := P.preparedBlocksProgress h
        exact ⟨by simp, by simp, by simp, h1, h2, h3⟩
      committedIsDone := P.committedIsDone
      pendingSchemaCurrent := P.pendingSchemaCurrent
      runningAction := by simp
      runDomainUncommitted := by simp
      runningBacked := by simp
    }
  · let sh := slotHitFn x mode skm
    let ldh := legacyDoneHitFn x mode skm ls lm
    let lph := legacyPendingHitFn x mode skm ls lm
    have hsm : mode = 0 → x.slotOverwritten = false := by
      intro hm0
      rcases hmode with ⟨hs0, _⟩ | hme
      · exact P.emptyNeverOverwritten hs0
      · rw [← hme] at hm0; exact P.scopedNeverOverwritten hm0
    have hlph_mode : lph = true → mode = 0 := by
      intro h; simp only [lph, legacyPendingHitFn, Bool.and_eq_true, beq_iff_eq] at h; exact h.1.2
    have hlive : mode = 1 → (if lph = true then true else x.legacyActive) = false := by
      intro hm1
      have hlf : lph = false := by
        cases hl : lph
        · rfl
        · have := hlph_mode hl; omega
      simp only [hlf, Bool.false_eq_true, ↓reduceIte]
      rcases hmode with ⟨_, hla⟩ | hme
      · exact hla
      · rw [← hme] at hm1; exact P.liveNoLegacy hm1
    have hph_cases : ∀ (y : RS), y = nextLookup x mode true skm ls lm odm inew sc c200 cp →
        y.phase = 0 ∨ y.phase = 1 ∨ y.phase = 4 := by
      intro y hy; subst hy; dsimp [nextLookup]
      cases slotHitFn x mode skm <;> cases odm <;> cases (x.slotStatus == 2) <;>
        cases legacyDoneHitFn x mode skm ls lm <;> cases legacyPendingHitFn x mode skm ls lm <;> simp
    refine {
      scopedNeverOverwritten := by simpa [nextLookup] using hsm
      emptyNeverOverwritten := by simpa [nextLookup] using P.emptyNeverOverwritten
      liveNoLegacy := by simpa [nextLookup, lph] using hlive
      preOverwriteCount := by simpa [nextLookup] using P.preOverwriteCount
      needCheckPendingUncommitted := fun h => by
        rcases hph_cases _ rfl with h0 | h1 | h4 <;> omega
      emptyUncommitted := fun hs0 hla => by
        simp only [nextLookup] at hs0 hla
        have hla' : x.legacyActive = false := by
          cases hx : x.legacyActive
          · rfl
          · simp [hx] at hla
        exact P.emptyUncommitted hs0 hla'
      needCheckNewClean := fun h4 => by
        simp only [nextLookup, ↓reduceIte, Bool.not_true, Bool.true_and] at h4 ⊢
        have hshF : sh = false := by
          cases hs : sh
          · rfl
          · have hs' : slotHitFn x mode skm = true := hs
            cases odm <;> simp [hs'] at h4
            split at h4 <;> omega
        have hldhF : ldh = false := by
          cases hd : ldh
          · rfl
          · have hs' : slotHitFn x mode skm = false := hshF
            have hd' : legacyDoneHitFn x mode skm ls lm = true := hd
            simp [hs', hd'] at h4
        have hlphF : lph = false := by
          cases hp : lph
          · rfl
          · have hs' : slotHitFn x mode skm = false := hshF
            have hd' : legacyDoneHitFn x mode skm ls lm = false := hldhF
            have hp' : legacyPendingHitFn x mode skm ls lm = true := hp
            simp [hs', hd', hp'] at h4
        simp only [lph, hlphF, Bool.false_eq_true, ↓reduceIte]
        constructor
        · intro hm0
          have hs0 : x.slotStatus = 0 := by
            simp only [sh, slotHitFn, hm0, beq_self_eq_true, Bool.true_or, Bool.and_true,
              bne_eq_false_iff_eq] at hshF
            exact hshF
          have hla : x.legacyActive = false := by
            cases hx : x.legacyActive
            · rfl
            · have hs' : slotHitFn x mode skm = false := hshF
              simp [lph, legacyPendingHitFn, hm0, hx] at hlphF
              rw [hm0] at hs'; rw [hs'] at hlphF; cases hlphF
          exact ⟨hs0, hla, (P.emptyUncommitted hs0 hla).1⟩
        · intro hm1 hs0
          have hla : x.legacyActive = false := by
            have := hlive hm1; simp [lph, hlphF] at this; exact this
          exact (P.emptyUncommitted hs0 hla).1
      needSlotTxClean := fun h5 => by
        rcases hph_cases _ rfl with h0 | h1 | h4 <;> omega
      pendingPhaseBacked := fun h => by
        have h1 : (nextLookup x mode true skm ls lm odm inew sc c200 cp).phase = 1 := by
          rcases hph_cases _ rfl with h0 | h1 | h4
          · rcases h with h | h | h <;> omega
          · exact h1
          · rcases h with h | h | h <;> omega
        simp only [nextLookup, ↓reduceIte, Bool.not_true, Bool.true_and] at h1 ⊢
        cases hs : sh
        · cases hd : ldh
          · cases hp : lph
            · simp [sh, hs, ldh, hd, lph, hp] at h1
            · right; simp [lph, hp]
          · simp [sh, hs, ldh, hd] at h1
        · cases odm
          · simp [sh, hs] at h1
          · rcases hstat with h0 | h1s | h2
            · simp [sh, slotHitFn, h0] at hs
            · left; exact h1s
            · simp [sh, hs, h2] at h1
      preparedBlocksProgress := fun h => by
        obtain ⟨_, _, _, h1, h2, h3⟩ := P.preparedBlocksProgress h
        have hpc := hph_cases _ rfl
        refine ⟨?_, ?_, ?_, h1, h2, ?_⟩
        · rcases hpc with h0 | h1p | h4p <;> omega
        · rcases hpc with h0 | h1p | h4p <;> omega
        · rcases hpc with h0 | h1p | h4p <;> omega
        · simp only [nextLookup, ↓reduceIte, Bool.true_and]
          rcases h3 with hs1 | hla
          · left; exact hs1
          · right; simp [hla]
      committedIsDone := by simpa [nextLookup] using P.committedIsDone
      pendingSchemaCurrent := fun hs1 => by
        simp only [nextLookup, ↓reduceIte, Bool.not_true] at hs1 ⊢
        have hpc := P.pendingSchemaCurrent hs1
        cases hs : sh
        · cases hp : lph
          · simp [sh, hs, lph, hp, hpc]
          · exfalso
            have hm0 := hlph_mode hp
            simp [sh, slotHitFn, hs1, hm0] at hs
        · have hs' : slotHitFn x mode skm = true := hs
          have hlpF : legacyPendingHitFn x mode skm ls lm = false := by simp [legacyPendingHitFn, hs']
          cases odm <;> simp [hs', hlpF, hs1, hpc]
      runningAction := fun h6 => by rcases hph_cases _ rfl with h0 | h1 | h4 <;> omega
      runDomainUncommitted := fun h6 => by rcases hph_cases _ rfl with h0 | h1 | h4 <;> omega
      runningBacked := fun h6 => by rcases hph_cases _ rfl with h0 | h1 | h4 <;> omega
    }

private theorem props_pendingTxCheck {x : RS} (P : Props x) (hp : x.phase = 1) (argPrepared : Bool) :
    Props (nextPendingTxCheck x argPrepared) := by
  have hbacked : x.slotStatus = 1 ∨ x.legacyActive = true := P.pendingPhaseBacked (.inl hp)
  dsimp only [nextPendingTxCheck]
  refine {
    scopedNeverOverwritten := P.scopedNeverOverwritten
    emptyNeverOverwritten := P.emptyNeverOverwritten
    liveNoLegacy := P.liveNoLegacy
    preOverwriteCount := P.preOverwriteCount
    needCheckPendingUncommitted := fun h => by
      cases h1 : (x.hasPreparedServiceTx || argPrepared) <;>
        cases h2 : (x.slotIsNew && !x.slotSchemaCurrent) <;> simp [h1, h2] at h
    emptyUncommitted := P.emptyUncommitted
    needCheckNewClean := fun h => by
      cases h1 : (x.hasPreparedServiceTx || argPrepared) <;>
        cases h2 : (x.slotIsNew && !x.slotSchemaCurrent) <;> simp [h1, h2] at h
    needSlotTxClean := fun h => by
      cases h1 : (x.hasPreparedServiceTx || argPrepared) <;>
        cases h2 : (x.slotIsNew && !x.slotSchemaCurrent) <;> simp [h1, h2] at h
    pendingPhaseBacked := fun _ => hbacked
    preparedBlocksProgress := fun h => by
      obtain ⟨_, _, _, h1, h2, h3⟩ := P.preparedBlocksProgress h
      have hT : x.hasPreparedServiceTx = true := h
      simp only [hT, Bool.true_or, ↓reduceIte]
      exact ⟨by simp, by simp, by simp, h1, h2, h3⟩
    committedIsDone := P.committedIsDone
    pendingSchemaCurrent := P.pendingSchemaCurrent
    runningAction := fun h => by
      cases h1 : (x.hasPreparedServiceTx || argPrepared) <;>
        cases h2 : (x.slotIsNew && !x.slotSchemaCurrent) <;> simp [h1, h2] at h
    runDomainUncommitted := fun h => by
      cases h1 : (x.hasPreparedServiceTx || argPrepared) <;>
        cases h2 : (x.slotIsNew && !x.slotSchemaCurrent) <;> simp [h1, h2] at h
    runningBacked := fun h => by
      cases h1 : (x.hasPreparedServiceTx || argPrepared) <;>
        cases h2 : (x.slotIsNew && !x.slotSchemaCurrent) <;> simp [h1, h2] at h
  }

private theorem props_inspectApplied {x : RS} (P : Props x) (hp : x.phase = 2) (appliedOk : Bool) :
    Props (nextInspectApplied x appliedOk) := by
  have hbacked : x.slotStatus = 1 ∨ x.legacyActive = true := P.pendingPhaseBacked (.inr (.inl hp))
  have hnoprep : x.hasPreparedServiceTx = false := by
    cases h : x.hasPreparedServiceTx
    · rfl
    · exact absurd hp (P.preparedBlocksProgress h).1
  dsimp only [nextInspectApplied]
  refine {
    scopedNeverOverwritten := P.scopedNeverOverwritten
    emptyNeverOverwritten := P.emptyNeverOverwritten
    liveNoLegacy := P.liveNoLegacy
    preOverwriteCount := fun hno => by
      obtain ⟨hcc, hpr⟩ := P.preOverwriteCount hno
      cases hdc : x.domainCommitted <;> cases appliedOk <;> simp [hdc, hcc, hpr]
    needCheckPendingUncommitted := fun h => by
      cases hdc : x.domainCommitted <;> cases appliedOk <;> simp [hdc] at h ⊢
    emptyUncommitted := fun hs0 hla => by rcases hbacked with hs1 | hla1 <;> simp_all
    needCheckNewClean := fun h => by cases h1 : (x.domainCommitted || appliedOk) <;> simp [h1] at h
    needSlotTxClean := fun h => by cases h1 : (x.domainCommitted || appliedOk) <;> simp [h1] at h
    pendingPhaseBacked := fun _ => hbacked
    preparedBlocksProgress := fun h => by simp [hnoprep] at h
    committedIsDone := P.committedIsDone
    pendingSchemaCurrent := P.pendingSchemaCurrent
    runningAction := fun h => by
      cases he : (x.domainCommitted || appliedOk)
      · simp [he] at h
      · left; simp
    runDomainUncommitted := fun h ha => by
      cases he : (x.domainCommitted || appliedOk)
      · simp [he] at h
      · simp [he] at ha
    runningBacked := fun _ _ => hbacked
  }

private theorem props_gateCheckPending {x : RS} (P : Props x) (hp : x.phase = 3) (checkOk : Bool) :
    Props (nextGateCheckPending x checkOk) := by
  have hbacked : x.slotStatus = 1 ∨ x.legacyActive = true := P.pendingPhaseBacked (.inr (.inr hp))
  have huncomm : x.domainCommitted = false := P.needCheckPendingUncommitted hp
  have hnoprep : x.hasPreparedServiceTx = false := by
    cases h : x.hasPreparedServiceTx
    · rfl
    · exact absurd hp (P.preparedBlocksProgress h).2.1
  dsimp only [nextGateCheckPending]
  refine {
    scopedNeverOverwritten := P.scopedNeverOverwritten
    emptyNeverOverwritten := P.emptyNeverOverwritten
    liveNoLegacy := P.liveNoLegacy
    preOverwriteCount := fun hno => by
      obtain ⟨hcc, hpr⟩ := P.preOverwriteCount hno
      simp [huncomm, hcc, hpr]
    needCheckPendingUncommitted := fun h => by cases checkOk <;> simp at h
    emptyUncommitted := fun hs0 hla => by rcases hbacked with hs1 | hla1 <;> simp_all
    needCheckNewClean := fun h => by cases checkOk <;> simp at h
    needSlotTxClean := fun h => by cases checkOk <;> simp at h
    pendingPhaseBacked := fun h => by cases checkOk <;> simp at h
    preparedBlocksProgress := fun h => by simp [hnoprep] at h
    committedIsDone := P.committedIsDone
    pendingSchemaCurrent := P.pendingSchemaCurrent
    runningAction := fun h => by cases checkOk <;> simp at h ⊢
    runDomainUncommitted := fun _ _ _ => huncomm
    runningBacked := fun _ _ => hbacked
  }

private theorem props_gateCheckNew {p : Params} {x : RS} (P : Props x) (hb : Bounds p x)
    (hp : x.phase = 4) (checkOk : Bool) :
    Props (nextGateCheckNew x checkOk) := by
  obtain ⟨hnc0, hnc1⟩ := P.needCheckNewClean hp
  have hm01 : x.slotMode = 0 ∨ x.slotMode = 1 := by have := hb.mode; omega
  dsimp only [nextGateCheckNew]
  cases checkOk
  · simp only [Bool.false_and, Bool.false_eq_true, ↓reduceIte, Bool.not_false]
    exact {
      scopedNeverOverwritten := P.scopedNeverOverwritten
      emptyNeverOverwritten := P.emptyNeverOverwritten
      liveNoLegacy := P.liveNoLegacy
      preOverwriteCount := P.preOverwriteCount
      needCheckPendingUncommitted := by simp
      emptyUncommitted := P.emptyUncommitted
      needCheckNewClean := by simp
      needSlotTxClean := by simp
      pendingPhaseBacked := by simp
      preparedBlocksProgress := fun h => by
        obtain ⟨_, _, _, h1, h2, h3⟩ := P.preparedBlocksProgress h
        exact ⟨by simp, by simp, by simp, h1, h2, h3⟩
      committedIsDone := P.committedIsDone
      pendingSchemaCurrent := P.pendingSchemaCurrent
      runningAction := by simp
      runDomainUncommitted := by simp
      runningBacked := by simp
    }
  · rcases hm01 with hm0 | hm1
    · obtain ⟨hs0, hla, hdc⟩ := hnc0 hm0
      have hnoprep : x.hasPreparedServiceTx = false := (P.emptyUncommitted hs0 hla).2
      simp only [hm0, beq_self_eq_true, Bool.and_true, ↓reduceIte, Bool.not_true,
        Nat.reduceBEq, Bool.false_eq_true, hdc, Bool.and_false]
      exact {
        scopedNeverOverwritten := fun _ => P.scopedNeverOverwritten hm0
        emptyNeverOverwritten := by simp
        liveNoLegacy := fun h => by simp at h
        preOverwriteCount := fun hno => by simpa [hdc] using P.preOverwriteCount hno
        needCheckPendingUncommitted := by simp
        emptyUncommitted := by simp
        needCheckNewClean := by simp
        needSlotTxClean := by simp
        pendingPhaseBacked := by simp
        preparedBlocksProgress := fun h => by simp [hnoprep] at h
        committedIsDone := by simp
        pendingSchemaCurrent := by simp
        runningAction := by simp
        runDomainUncommitted := fun _ _ _ => rfl
        runningBacked := by simp
      }
    · simp only [hm1, Nat.reduceBEq, Bool.and_false, Bool.false_eq_true, ↓reduceIte,
        Bool.not_true, beq_self_eq_true]
      exact {
        scopedNeverOverwritten := fun h => by simp at h
        emptyNeverOverwritten := P.emptyNeverOverwritten
        liveNoLegacy := fun _ => P.liveNoLegacy hm1
        preOverwriteCount := P.preOverwriteCount
        needCheckPendingUncommitted := by simp
        emptyUncommitted := P.emptyUncommitted
        needCheckNewClean := by simp
        needSlotTxClean := fun _ => ⟨rfl, hnc1 hm1⟩
        pendingPhaseBacked := by simp
        preparedBlocksProgress := fun h => by
          obtain ⟨_, _, _, h1, h2, h3⟩ := P.preparedBlocksProgress h
          exact ⟨by simp, by simp, by simp, h1, h2, h3⟩
        committedIsDone := P.committedIsDone
        pendingSchemaCurrent := P.pendingSchemaCurrent
        runningAction := by simp
        runDomainUncommitted := by simp
        runningBacked := by simp
      }

private theorem props_slotPendingTxCheck {x : RS} (P : Props x) (hp : x.phase = 5) (argPrepared : Bool) :
    Props (nextSlotPendingTxCheck x argPrepared) := by
  obtain ⟨hm1, hs0dc⟩ := P.needSlotTxClean hp
  dsimp only [nextSlotPendingTxCheck]
  cases heff : (x.hasPreparedServiceTx || argPrepared)
  · have hnoprep : x.hasPreparedServiceTx = false := by
      cases hx : x.hasPreparedServiceTx
      · rfl
      · simp [hx] at heff
    simp only [Bool.not_false, ↓reduceIte, Bool.true_and, Bool.false_eq_true]
    cases hs0 : (x.slotStatus == 0)
    · have hne0 : (x.slotStatus != 0) = true := by simp [bne, hs0]
      simp only [hne0, Bool.or_true, ↓reduceIte, Bool.false_and]
      exact {
        scopedNeverOverwritten := fun h => by simp [hm1] at h
        emptyNeverOverwritten := by simp
        liveNoLegacy := P.liveNoLegacy
        preOverwriteCount := by simp
        needCheckPendingUncommitted := by simp
        emptyUncommitted := by simp
        needCheckNewClean := by simp
        needSlotTxClean := by simp
        pendingPhaseBacked := by simp
        preparedBlocksProgress := fun h => by simp [hnoprep] at h
        committedIsDone := by simp
        pendingSchemaCurrent := by simp
        runningAction := by simp
        runDomainUncommitted := by simp
        runningBacked := by simp
      }
    · have hs0eq : x.slotStatus = 0 := by simpa using hs0
      have hne0 : (x.slotStatus != 0) = false := by simp [hs0eq]
      have hdc : x.domainCommitted = false := hs0dc hs0eq
      simp only [hne0, Bool.or_false, Bool.false_eq_true, ↓reduceIte, hdc, Bool.and_false]
      exact {
        scopedNeverOverwritten := fun h => by simp [hm1] at h
        emptyNeverOverwritten := by simp
        liveNoLegacy := P.liveNoLegacy
        preOverwriteCount := fun hno => by simpa [hdc] using P.preOverwriteCount hno
        needCheckPendingUncommitted := by simp
        emptyUncommitted := by simp
        needCheckNewClean := by simp
        needSlotTxClean := by simp
        pendingPhaseBacked := by simp
        preparedBlocksProgress := fun h => by simp [hnoprep] at h
        committedIsDone := by simp
        pendingSchemaCurrent := by simp
        runningAction := by simp
        runDomainUncommitted := fun _ _ _ => rfl
        runningBacked := by simp
      }
  · simp only [Bool.not_true, Bool.false_eq_true, ↓reduceIte, Bool.false_and]
    exact {
      scopedNeverOverwritten := P.scopedNeverOverwritten
      emptyNeverOverwritten := P.emptyNeverOverwritten
      liveNoLegacy := P.liveNoLegacy
      preOverwriteCount := P.preOverwriteCount
      needCheckPendingUncommitted := by simp
      emptyUncommitted := P.emptyUncommitted
      needCheckNewClean := by simp
      needSlotTxClean := by simp
      pendingPhaseBacked := by simp
      preparedBlocksProgress := fun h => by
        obtain ⟨_, _, _, h1, h2, h3⟩ := P.preparedBlocksProgress h
        exact ⟨by simp, by simp, by simp, h1, h2, h3⟩
      committedIsDone := P.committedIsDone
      pendingSchemaCurrent := P.pendingSchemaCurrent
      runningAction := by simp
      runDomainUncommitted := by simp
      runningBacked := by simp
    }

private theorem props_stageTxCommit {x : RS} (P : Props x)
    (hp : x.phase = 6) (ha : x.lastAction = 14)
    (hnp : x.hasPreparedServiceTx = false) (hncd : x.committedDone = false)
    (cm c200 pub : Bool) :
    Props (nextStageTxCommit x cm c200 pub) := by
  have hdc : x.domainCommitted = false := P.runDomainUncommitted hp ha hncd
  dsimp only [nextStageTxCommit]
  exact {
    scopedNeverOverwritten := P.scopedNeverOverwritten
    emptyNeverOverwritten := by simp
    liveNoLegacy := P.liveNoLegacy
    preOverwriteCount := fun hno => by
      obtain ⟨hcc, hpr⟩ := P.preOverwriteCount hno
      cases cm <;> simp [hdc, hcc, hpr]
    needCheckPendingUncommitted := by simp [hp]
    emptyUncommitted := by simp
    needCheckNewClean := by simp [hp]
    needSlotTxClean := by simp [hp]
    pendingPhaseBacked := by simp [hp]
    preparedBlocksProgress := fun h => by simp [hnp] at h
    committedIsDone := by simp
    pendingSchemaCurrent := by simp
    runningAction := fun _ => .inr ha
    runDomainUncommitted := by simp
    runningBacked := by simp
  }

private theorem props_crashInRunning {x : RS} (P : Props x) (hp : x.phase = 6)
    (da sp c200 : Bool) (hnotboth : !(da && sp) = true) :
    Props (nextCrashInRunning x da sp c200) := by
  have hnoprep : x.hasPreparedServiceTx = false := by
    cases h : x.hasPreparedServiceTx
    · rfl
    · exact absurd hp (P.preparedBlocksProgress h).2.2.1
  dsimp only [nextCrashInRunning]
  refine {
    scopedNeverOverwritten := P.scopedNeverOverwritten
    emptyNeverOverwritten := P.emptyNeverOverwritten
    liveNoLegacy := P.liveNoLegacy
    preOverwriteCount := fun hno => by
      obtain ⟨hcc, hpr⟩ := P.preOverwriteCount hno
      cases hcd : x.committedDone <;> cases hact : (x.lastAction == 14) <;> cases da <;>
        cases hdc : x.domainCommitted <;> simp [hdc, hcc, hpr]
    needCheckPendingUncommitted := by simp
    emptyUncommitted := fun hs0 hla => by
      dsimp only at hs0 hla
      cases hcd : x.committedDone
      · rcases P.runningBacked hp hcd with hs1 | hla1 <;> simp_all
      · have hs2 := P.committedIsDone hcd; omega
    needCheckNewClean := by simp
    needSlotTxClean := by simp
    pendingPhaseBacked := by simp
    preparedBlocksProgress := fun h => by
      simp only [hnoprep] at h
      split at h
      · rename_i hprep
        simp only [Bool.and_eq_true, Bool.not_eq_true', beq_iff_eq] at hprep
        obtain ⟨⟨hcdF, ha14⟩, hspT⟩ := hprep
        have hdaF : da = false := by cases da <;> simp [hspT] at hnotboth ⊢
        have hdcF : x.domainCommitted = false := P.runDomainUncommitted hp ha14 hcdF
        exact ⟨by simp, by simp, by simp, hcdF, by simp [hdaF, hdcF], P.runningBacked hp hcdF⟩
      · cases h
    committedIsDone := P.committedIsDone
    pendingSchemaCurrent := P.pendingSchemaCurrent
    runningAction := by simp
    runDomainUncommitted := by simp
    runningBacked := by simp
  }

private theorem props_recoverBoardTx {x : RS} (P : Props x) (hp : x.phase = 0) :
    Props (nextRecoverBoardTx x) := by
  dsimp only [nextRecoverBoardTx]
  exact {
    scopedNeverOverwritten := P.scopedNeverOverwritten
    emptyNeverOverwritten := by simp
    liveNoLegacy := P.liveNoLegacy
    preOverwriteCount := fun hno => by
      obtain ⟨hcc, hpr⟩ := P.preOverwriteCount hno
      cases hdc : x.domainCommitted <;> simp [hdc, hcc, hpr]
    needCheckPendingUncommitted := by simp [hp]
    emptyUncommitted := by simp
    needCheckNewClean := by simp [hp]
    needSlotTxClean := by simp [hp]
    pendingPhaseBacked := by simp [hp]
    preparedBlocksProgress := by simp
    committedIsDone := by simp
    pendingSchemaCurrent := by simp
    runningAction := by simp [hp]
    runDomainUncommitted := by simp [hp]
    runningBacked := by simp [hp]
  }

private theorem props_finish {x : RS} (P : Props x) (hp : x.phase = 6)
    (cd cm : Bool) (ok : Nat) (c200 cp : Bool) :
    Props (nextFinish x cd cm ok c200 cp) := by
  have hnoprep : x.hasPreparedServiceTx = false := by
    cases h : x.hasPreparedServiceTx
    · rfl
    · exact absurd hp (P.preparedBlocksProgress h).2.2.1
  dsimp only [nextFinish]
  refine {
    scopedNeverOverwritten := P.scopedNeverOverwritten
    emptyNeverOverwritten := fun hs0 => by
      have hx0 : x.slotStatus = 0 := by
        split at hs0
        · cases hs0
        · split at hs0
          · exact hs0
          · cases hs0
      exact P.emptyNeverOverwritten hx0
    liveNoLegacy := P.liveNoLegacy
    preOverwriteCount := fun hno => by
      obtain ⟨hcc, hpr⟩ := P.preOverwriteCount hno
      cases hok : ((!(x.committedDone || cd) && (ok == 0)) ||
          ((x.committedDone || cd) && (if x.committedDone then x.committedMatch else cm))) <;>
        cases hdc : x.domainCommitted <;> simp [hdc, hcc, hpr]
    needCheckPendingUncommitted := by simp
    emptyUncommitted := fun hs0 hla => by
      have hx0 : x.slotStatus = 0 := by
        split at hs0
        · cases hs0
        · split at hs0
          · exact hs0
          · cases hs0
      cases hcd : x.committedDone
      · rcases P.runningBacked hp hcd with hs1 | hla1 <;> simp_all
      · have hs2 := P.committedIsDone hcd; omega
    needCheckNewClean := by simp
    needSlotTxClean := by simp
    pendingPhaseBacked := by simp
    preparedBlocksProgress := fun h => by simp [hnoprep] at h
    committedIsDone := fun h => by dsimp only at h ⊢; simp only [h, ↓reduceIte]
    pendingSchemaCurrent := fun hs1 => by
      split at hs1
      · cases hs1
      · split at hs1
        · exact P.pendingSchemaCurrent hs1
        · cases hs1
    runningAction := by simp
    runDomainUncommitted := by simp
    runningBacked := by simp
  }

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hb⟩ := shape hc
  have P := hp x rfl
  intro y hy
  rcases accepted_cases h with
    ⟨mode, kv, skm, ls, lm, odm, inew, sc, c200, cp, rfl⟩ |
    ⟨pr, rfl⟩ | ⟨ap, rfl⟩ | ⟨ck, rfl⟩ | ⟨ck, rfl⟩ | ⟨pr, rfl⟩ | rfl |
    ⟨cm, c200, pub, rfl⟩ | ⟨da, sp, c200, rfl⟩ | rfl |
    ⟨cd, cm, ok, c200, cp, rfl⟩ | ⟨c200, cp, rfl⟩ | ⟨sv, ro, rto, sc, rfl⟩
  · rw [step_lookup p x hb] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy; exact props_lookup P hb hg
    · cases h
  · rw [step_pendingTxCheck] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy; exact props_pendingTxCheck P hg pr
    · cases h
  · rw [step_inspectApplied p x hb] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy; exact props_inspectApplied P hg.1 ap
    · cases h
  · rw [step_gateCheckPending p x hb] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy; exact props_gateCheckPending P hg.1 ck
    · cases h
  · rw [step_gateCheckNew p x hb] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy; exact props_gateCheckNew P hb hg.1 ck
    · cases h
  · rw [step_slotPendingTxCheck p x hb] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy; exact props_slotPendingTxCheck P hg.1 pr
    · cases h
  · rw [step_otherScopeWrite] at h; split at h
    · cases h; cases enc_inj hy
      exact {
        scopedNeverOverwritten := P.scopedNeverOverwritten
        emptyNeverOverwritten := P.emptyNeverOverwritten
        liveNoLegacy := P.liveNoLegacy
        preOverwriteCount := P.preOverwriteCount
        needCheckPendingUncommitted := P.needCheckPendingUncommitted
        emptyUncommitted := P.emptyUncommitted
        needCheckNewClean := P.needCheckNewClean
        needSlotTxClean := P.needSlotTxClean
        pendingPhaseBacked := P.pendingPhaseBacked
        preparedBlocksProgress := P.preparedBlocksProgress
        committedIsDone := P.committedIsDone
        pendingSchemaCurrent := P.pendingSchemaCurrent
        runningAction := P.runningAction
        runDomainUncommitted := P.runDomainUncommitted
        runningBacked := P.runningBacked
      }
    · cases h
  · rw [step_stageTxCommit p x hb] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy
      exact props_stageTxCommit P hg.1 hg.2.1 hg.2.2.1 hg.2.2.2.1 cm c200 pub
    · cases h
  · rw [step_crashInRunning p x hb] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy
      exact props_crashInRunning P hg.1 da sp c200 hg.2.1
    · cases h
  · rw [step_recoverBoardTx p x hb] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy; exact props_recoverBoardTx P hg.1
    · cases h
  · rw [step_finish p x hb] at h; dsimp only at h
    by_cases hcond : ok < 3 ∧ x.phase = 6 ∧
        ((((!(x.committedDone || cd) && (ok == 0)) ||
          ((x.committedDone || cd) && (if x.committedDone then x.committedMatch else cm))) &&
          !x.domainCommitted = true) → x.commitCount + 1 ≤ p "maxOps")
    · rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)] at h
      cases h; cases enc_inj hy
      exact props_finish P hcond.2.1 cd cm ok c200 cp
    · rw [ite_eq_right_of_eq_false _ _ (eq_false hcond)] at h; cases h
  · rw [step_replay] at h; split at h
    · rename_i hg; cases h; cases enc_inj hy
      exact {
        scopedNeverOverwritten := P.scopedNeverOverwritten
        emptyNeverOverwritten := P.emptyNeverOverwritten
        liveNoLegacy := P.liveNoLegacy
        preOverwriteCount := P.preOverwriteCount
        needCheckPendingUncommitted := P.needCheckPendingUncommitted
        emptyUncommitted := P.emptyUncommitted
        needCheckNewClean := P.needCheckNewClean
        needSlotTxClean := P.needSlotTxClean
        pendingPhaseBacked := P.pendingPhaseBacked
        preparedBlocksProgress := P.preparedBlocksProgress
        committedIsDone := P.committedIsDone
        pendingSchemaCurrent := P.pendingSchemaCurrent
        runningAction := fun h6 => by simp [nextReplay, hg.1] at h6
        runDomainUncommitted := fun h6 => by simp [nextReplay, hg.1] at h6
        runningBacked := fun h6 => by simp [nextReplay, hg.1] at h6
      }
    · cases h
  · rw [step_checkObservation] at h; split at h
    · cases h; cases enc_inj hy; exact P
    · cases h

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

/-! ## Core safety theorems -/

/-- No double domain effect:
1. A `scoped` receipt is never overwritten by another key (`slotOverwritten = false`),
   so `commitCount <= 1` and `postCommitRuns = 0` hold permanently.
2. A `liveSlot` receipt satisfies `commitCount <= 1` and `postCommitRuns = 0`
   until a different key for the same execution overwrites the slot
   (`slotOverwritten = true`). -/
theorem no_double_domain_effect {p : Params} {x : RS} (hr : Reachable M p (enc x)) :
    (x.slotMode = 0 → x.slotOverwritten = false) ∧
    (x.slotOverwritten = false → x.commitCount ≤ 1 ∧ x.postCommitRuns = 0) := by
  have P := (reachable_inv hr).2 x rfl
  refine ⟨P.scopedNeverOverwritten, fun hno => ?_⟩
  obtain ⟨hcc, hpr⟩ := P.preOverwriteCount hno
  exact ⟨by cases hdc : x.domainCommitted <;> simp [hdc] at hcc <;> omega, hpr⟩

theorem scoped_no_double_domain_effect {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hscoped : x.slotMode = 0) :
    x.commitCount ≤ 1 ∧ x.postCommitRuns = 0 := by
  obtain ⟨h1, h2⟩ := no_double_domain_effect hr
  exact h2 (h1 hscoped)

/-- A prepared `serviceGroup` board transaction blocks both pending inspection
(`pendingTxCheck`) and `liveSlot` overwrite (`slotPendingTxCheck`), leaving the
slot status unchanged and never advancing into `pendingTxCleared`,
`needCheckPending`, or `running`. -/
theorem prepared_tx_blocks_inspection_and_slot_overwrite {p : Params} {x : RS} (hb : Bounds p x) :
    (∀ argPrepared, x.phase = 1 → (x.hasPreparedServiceTx || argPrepared) = true →
      ∃ y, step M p (enc x) ⟨"pendingTxCheck", [boolV argPrepared]⟩ = some (enc y) ∧
        y.phase = 0 ∧ y.lastAction = 3 ∧ y.slotStatus = x.slotStatus) ∧
    (∀ argPrepared, x.phase = 5 → (x.hasPreparedServiceTx || argPrepared) = true →
      ∃ y, step M p (enc x) ⟨"slotPendingTxCheck", [boolV argPrepared]⟩ = some (enc y) ∧
        y.phase = 0 ∧ y.lastAction = 3 ∧ y.slotStatus = x.slotStatus ∧
        y.slotOverwritten = x.slotOverwritten) := by
  constructor
  · intro argPrepared hp heff
    refine ⟨nextPendingTxCheck x argPrepared, by rw [step_pendingTxCheck, ite_eq_left_of_eq_true _ _ (eq_true hp)], ?_⟩
    simp [nextPendingTxCheck, heff]
  · intro argPrepared hp heff
    refine ⟨nextSlotPendingTxCheck x argPrepared, ?_, ?_⟩
    · rw [step_slotPendingTxCheck p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp, by simp [heff]⟩)]
    · simp [nextSlotPendingTxCheck, heff]

/-- Scope isolation and non-preemption:
1. `otherScopeWrite` strictly preserves every receipt field of the target scope.
2. `gateCheckNew(false)` returns `refuseCheck` (`5`) to `idle` and preserves
   `slotStatus` (leaving an empty slot at `none` and preserving an existing
   `liveSlot` receipt). -/
theorem scope_isolation_and_non_preemption {p : Params} {x : RS} (hb : Bounds p x) :
    (x.otherScopeWrites + 1 ≤ p "maxOps" →
      step M p (enc x) ⟨"otherScopeWrite", []⟩ =
        some (enc { x with otherScopeWrites := x.otherScopeWrites + 1 })) ∧
    (x.phase = 4 →
      ∃ y, step M p (enc x) ⟨"gateCheckNew", [boolV false]⟩ = some (enc y) ∧
        y.phase = 0 ∧ y.lastAction = 5 ∧ y.slotStatus = x.slotStatus) := by
  constructor
  · intro ho; rw [step_otherScopeWrite, ite_eq_left_of_eq_true _ _ (eq_true ho)]
  · intro hp
    refine ⟨nextGateCheckNew x false, by rw [step_gateCheckNew p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp, by simp⟩)], ?_⟩
    simp [nextGateCheckNew]

/-- An `applied()` hit in `inspectApplied` jumps directly to `running` with
`finishApplied` (`13`), skipping `needCheckPending`/`check()` and `runDomain`
without incrementing `postCommitRuns`. -/
theorem applied_hit_skips_check_and_run {p : Params} {x : RS} (hb : Bounds p x)
    (hp : x.phase = 2) (appliedOk : Bool)
    (heff : (x.domainCommitted || appliedOk) = true)
    (hroom : x.domainCommitted = false → x.commitCount + 1 ≤ p "maxOps") :
    ∃ y, step M p (enc x) ⟨"inspectApplied", [boolV appliedOk]⟩ = some (enc y) ∧
      y.phase = 6 ∧ y.lastAction = 13 ∧ y.postCommitRuns = x.postCommitRuns := by
  refine ⟨nextInspectApplied x appliedOk, ?_, ?_⟩
  · have hstep : x.phase = 2 ∧ ((x.domainCommitted || appliedOk) && !x.domainCommitted = true →
        x.commitCount + 1 ≤ p "maxOps") := by
      refine ⟨hp, fun hc => ?_⟩
      cases hdc : x.domainCommitted
      · exact hroom hdc
      · simp [hdc] at hc
    rw [step_inspectApplied p x hb, ite_eq_left_of_eq_true _ _ (eq_true hstep)]
  · simp [nextInspectApplied, heff]

/-- Committed receipt precedence in `finish`: when a `done` receipt is already
committed (`x.committedDone || argCommittedDone = true`), `finish` never
overwrites it with `outKind` (`ok`, `apiErr`, or `transient`):
- mismatch -> `refuseMismatch` (`2`),
- match with unpublished `confirm:` 200 OK -> `refuseConfirmUnpublished` (`6`)
  preserving `slotStatus = done`,
- match and publishable -> `replay` (`7`) preserving `slotStatus = done`. -/
theorem committed_receipt_precedence {p : Params} {x : RS} (hb : Bounds p x)
    (hp : x.phase = 6) (cd cm : Bool) (outKind : Nat) (ho : outKind < 3)
    (c200 cp : Bool) (hcd : (x.committedDone || cd) = true)
    (hroom : (if x.committedDone then x.committedMatch else cm) = true →
      x.domainCommitted = false → x.commitCount + 1 ≤ p "maxOps") :
    let effCM := if x.committedDone then x.committedMatch else cm
    let effC200 := if x.committedDone then x.slotIsConfirm200 || c200 else c200
    let effCPub := if x.committedDone then (!x.slotIsConfirm200 || x.confirmPublished) && cp else cp
    ∃ y, step M p (enc x) ⟨"finish", [boolV cd, boolV cm, enumV outKind, boolV c200, boolV cp]⟩ =
        some (enc y) ∧
      y.phase = 0 ∧ y.slotStatus = 2 ∧
      y.lastAction = (if !effCM then 2 else if effC200 && !effCPub then 6 else 7) := by
  dsimp only
  refine ⟨nextFinish x cd cm outKind c200 cp, ?_, ?_⟩
  · rw [step_finish p x hb]
    have hcond : outKind < 3 ∧ x.phase = 6 ∧
        (((!(x.committedDone || cd) && (outKind == 0)) ||
          ((x.committedDone || cd) && (if x.committedDone then x.committedMatch else cm))) &&
          !x.domainCommitted = true → x.commitCount + 1 ≤ p "maxOps") := by
      refine ⟨ho, hp, fun hc => ?_⟩
      simp only [hcd, Bool.not_true, Bool.false_and, Bool.false_or, Bool.true_and,
        Bool.and_eq_true, Bool.not_eq_true'] at hc
      exact hroom hc.1 hc.2
    dsimp only
    rw [ite_eq_left_of_eq_true _ _ (eq_true hcond)]
  · simp [nextFinish, hcd]

/-- Transient errors (`Internal`/`NotReady`, `outKind = 2`) in `finish` without
a committed receipt preserve `slotStatus` (`pending` stays `pending`, never
`done`) and emit `keepPending` (`15`). -/
theorem transient_error_preserves_pending {p : Params} {x : RS} (hb : Bounds p x)
    (hp : x.phase = 6) (hncd : x.committedDone = false) (cm c200 cp : Bool) :
    ∃ y, step M p (enc x) ⟨"finish", [boolV false, boolV cm, enumV 2, boolV c200, boolV cp]⟩ =
        some (enc y) ∧
      y.phase = 0 ∧ y.lastAction = 15 ∧ y.slotStatus = x.slotStatus := by
  refine ⟨nextFinish x false cm 2 c200 cp, ?_, ?_⟩
  · rw [step_finish p x hb]; dsimp only
    rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨by decide, hp, by simp [hncd]⟩)]
  · simp [nextFinish, hncd]

/-- A legacy schema-0 pending `new` receipt (`slotIsNew = true ∧ slotSchemaCurrent = false`)
is conservatively refused by `pendingTxCheck` (`refuseLegacyNew = 4`) and never
advances to `inspectApplied` or `running`. -/
theorem legacy_new_pending_refused {p : Params} {x : RS}
    (hp : x.phase = 1) (hnp : x.hasPreparedServiceTx = false)
    (hnew : x.slotIsNew = true) (hsch : x.slotSchemaCurrent = false) :
    ∃ y, step M p (enc x) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc y) ∧
      y.phase = 0 ∧ y.lastAction = 4 ∧ y.slotStatus = x.slotStatus := by
  refine ⟨nextPendingTxCheck x false, by rw [step_pendingTxCheck, ite_eq_left_of_eq_true _ _ (eq_true hp)], ?_⟩
  simp [nextPendingTxCheck, hnp, hnew, hsch]

/-- Across all three replay paths (`lookup` on `slotDone`, `lookup` on
`legacyDone`, `finish` on `committedDone`, and explicit `replay`), a `confirm:`
200 OK receipt with `confirmPublished = false` is always refused with
`refuseConfirmUnpublished` (`6`) and never replayed (`7`). -/
theorem confirm_replay_requires_published_op {p : Params} {x : RS} (hb : Bounds p x) :
    (∀ mode skm ls lm inew sc,
      mode < 2 → ls < 3 → x.phase = 0 → x.slotStatus = 2 → x.slotMode = mode →
      (mode = 0 ∨ skm = true) →
      ∃ y, step M p (enc x) ⟨"lookup", [enumV mode, boolV true, boolV skm, enumV ls,
        boolV lm, boolV true, boolV inew, boolV sc, boolV true, boolV false]⟩ = some (enc y) ∧
        y.lastAction = 6 ∧ y.phase = 0) ∧
    (∀ mode skm inew sc,
      mode < 2 → x.phase = 0 → x.slotStatus = 0 → x.legacyActive = false →
      ∃ y, step M p (enc x) ⟨"lookup", [enumV mode, boolV true, boolV skm, enumV 2,
        boolV true, boolV true, boolV inew, boolV sc, boolV true, boolV false]⟩ = some (enc y) ∧
        y.lastAction = 6 ∧ y.phase = 0) ∧
    (∀ cd outKind,
      x.phase = 6 → outKind < 3 → (x.committedDone || cd) = true →
      (if x.committedDone then x.committedMatch else true) = true →
      (x.domainCommitted = false → x.commitCount + 1 ≤ p "maxOps") →
      ∃ y, step M p (enc x) ⟨"finish", [boolV cd, boolV true, enumV outKind,
        boolV true, boolV false]⟩ = some (enc y) ∧
        y.lastAction = 6 ∧ y.slotStatus = 2 ∧ y.phase = 0) ∧
    (x.phase = 0 → x.slotStatus = 2 →
      ∃ y, step M p (enc x) ⟨"replay", [boolV true, boolV false]⟩ = some (enc y) ∧
        y.lastAction = 6 ∧ y.slotStatus = 2) := by
  refine ⟨?_, ?_, ?_, ?_⟩
  · intro mode skm ls lm inew sc hm hls hp hs2 hmode hkey
    refine ⟨nextLookup x mode true skm ls lm true inew sc true false,
      by rw [step_lookup p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hm, hls, hp, .inr hmode⟩)], ?_⟩
    have hsh : slotHitFn x mode skm = true := by
      rcases hkey with rfl | rfl <;> simp [slotHitFn, hs2]
    simp [nextLookup, hsh, hs2, slotConfirmBlockedFn]
  · intro mode skm inew sc hm hp hs0 hla
    refine ⟨nextLookup x mode true skm 2 true true inew sc true false,
      by rw [step_lookup p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hm, by decide, hp, .inl ⟨hs0, hla⟩⟩)], ?_⟩
    simp [nextLookup, slotHitFn, legacyDoneHitFn, hs0, hla]
  · intro cd ok hp ho hcd hcm hroom
    obtain ⟨y, hy, hp', hs', ha'⟩ :=
      committed_receipt_precedence hb hp cd true ok ho true false hcd (fun _ hdc => hroom hdc)
    refine ⟨y, hy, ?_, hs', hp'⟩
    have hc200 : (if x.committedDone then x.slotIsConfirm200 || true else true) = true := by
      cases x.committedDone <;> simp
    have hcp : (if x.committedDone then (!x.slotIsConfirm200 || x.confirmPublished) && false else false) = false := by
      cases x.committedDone <;> simp
    simpa [hcm, hc200, hcp] using ha'
  · intro hp hs2
    refine ⟨nextReplay x true false, by rw [step_replay, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp, hs2⟩)], ?_⟩
    simp [nextReplay, slotConfirmBlockedFn, hs2]

/-- Lazy lookup independence justifying the Go shell's short-circuit I/O:
1. An invalid key always returns `refuseInvalidKey` (`1`) independently of disk
   observations.
2. On a slot hit (`slotStatus != 0` and `scoped ∨ slotKeyMatch`), the lookup
   decision is completely independent of `legacyStatus` and `legacyMatch`. -/
theorem lookup_lazy_independence (x : RS) :
    (∀ mode skm ls lm odm inew sc c200 cp,
      (nextLookup x mode false skm ls lm odm inew sc c200 cp).lastAction = 1 ∧
      (nextLookup x mode false skm ls lm odm inew sc c200 cp).phase = 0) ∧
    (∀ mode skm ls1 lm1 ls2 lm2 odm inew sc c200 cp,
      slotHitFn x mode skm = true →
      nextLookup x mode true skm ls1 lm1 odm inew sc c200 cp =
      nextLookup x mode true skm ls2 lm2 odm inew sc c200 cp) := by
  constructor
  · intro mode skm ls lm odm inew sc c200 cp; simp [nextLookup]
  · intro mode skm ls1 lm1 ls2 lm2 odm inew sc c200 cp hsh
    simp [nextLookup, legacyDoneHitFn, legacyPendingHitFn, hsh]

/-- Pure observation input and task claimed-state guard specification. -/
theorem observation_guard_spec (p : Params) (x : RS) (sv ro rto sc : Bool) :
    (step M p (enc x) ⟨"checkObservation", [boolV sv, boolV ro, boolV rto, boolV sc]⟩).isSome ↔
      (sv = true ∧ ro = true ∧ rto = true ∧ sc = true) := by
  rw [step_checkObservation]
  by_cases h : sv = true ∧ ro = true ∧ rto = true ∧ sc = true <;> simp [h]

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``no_double_domain_effect,
  ``scoped_no_double_domain_effect,
  ``prepared_tx_blocks_inspection_and_slot_overwrite,
  ``scope_isolation_and_non_preemption,
  ``applied_hit_skips_check_and_run,
  ``committed_receipt_precedence,
  ``transient_error_preserves_pending,
  ``legacy_new_pending_refused,
  ``confirm_replay_requires_published_op,
  ``lookup_lazy_independence,
  ``observation_guard_spec
]

end KanderFormal.Proofs.ServerReceipt
