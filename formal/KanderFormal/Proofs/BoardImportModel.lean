import KanderFormal.Machines.BoardImport
import KanderFormal.Obligations

/-! Event specification tables, finite graph-level merge closure model, and
internal cardinality/progress lemmas for `Machines.BoardImport`. Top-level
safety certificates, closure theorems, and negative controls live in
`KanderFormal.Proofs.BoardImport`. -/
namespace KanderFormal.Proofs.BoardImport

open KanderFormal KanderFormal.Machines.BoardImport

private abbrev M := boardImportMachine

def p0 : Params := fun _ => 0

def runEv (name : String) (args : List Bool) : State × Bool :=
  run M p0 (initial M p0) ⟨name, args.map boolV⟩

def fieldOf (field name : String) (args : List Bool) : Option Val :=
  lookup field (runEv name args).1

/-! ## Event specification tables -/

theorem checkRecordLayout_spec (isAtomicRemnant underKander knownRecord : Bool) :
    fieldOf "layout" "checkRecordLayout" [isAtomicRemnant, underKander, knownRecord] =
      some (enumV (if isAtomicRemnant then 0 else if underKander && !knownRecord then 1 else 0)) := by
  cases isAtomicRemnant <;> cases underKander <;> cases knownRecord <;> rfl

theorem chooseImportMode_spec (hasEntries hasProblems hasPersistent : Bool) :
    fieldOf "mode" "chooseImportMode" [hasEntries, hasProblems, hasPersistent] =
      some (enumV (if !hasEntries && !hasProblems && !hasPersistent then 0 else 1)) := by
  cases hasEntries <;> cases hasProblems <;> cases hasPersistent <;> rfl

theorem classifyCard_spec (inTarget filesSame targetClaim targetBlocked : Bool) :
    fieldOf "cardIdentical" "classifyCard" [inTarget, filesSame, targetClaim, targetBlocked] =
      some (boolV (inTarget && filesSame)) ∧
    fieldOf "cardBlocked" "classifyCard" [inTarget, filesSame, targetClaim, targetBlocked] =
      some (boolV (if inTarget then !filesSame else targetClaim || targetBlocked)) := by
  cases inTarget <;> cases filesSame <;> cases targetClaim <;> cases targetBlocked <;> exact ⟨rfl, rfl⟩

theorem classifyRecord_spec (inTarget filesSame : Bool) :
    fieldOf "recordSame" "classifyRecord" [inTarget, filesSame] =
      some (boolV (inTarget && filesSame)) ∧
    fieldOf "recordDifferent" "classifyRecord" [inTarget, filesSame] =
      some (boolV (inTarget && !filesSame)) ∧
    fieldOf "conflictRecorded" "classifyRecord" [inTarget, filesSame] =
      some (boolV (inTarget && !filesSame)) ∧
    fieldOf "propagateOwners" "classifyRecord" [inTarget, filesSame] =
      some (boolV (inTarget && !filesSame)) := by
  cases inTarget <;> cases filesSame <;> exact ⟨rfl, rfl, rfl, rfl⟩

theorem propagateDirectConflict_spec (ownerInSource ownerIdentical ownerBlocked : Bool) :
    fieldOf "cardIdentical" "propagateDirectConflict" [ownerInSource, ownerIdentical, ownerBlocked] =
      some (boolV ownerIdentical) ∧
    fieldOf "cardBlocked" "propagateDirectConflict" [ownerInSource, ownerIdentical, ownerBlocked] =
      some (boolV (if ownerInSource then true else ownerBlocked)) := by
  cases ownerInSource <;> cases ownerIdentical <;> cases ownerBlocked <;> exact ⟨rfl, rfl⟩

theorem propagateShared_spec (recordSame isOp anyBlocked inSource ident blk : Bool) :
    let trig := !recordSame && !isOp && anyBlocked && inSource && !ident && !blk
    fieldOf "cardIdentical" "propagateShared" [recordSame, isOp, anyBlocked, inSource, ident, blk] =
      some (boolV ident) ∧
    fieldOf "cardBlocked" "propagateShared" [recordSame, isOp, anyBlocked, inSource, ident, blk] =
      some (boolV (blk || trig)) ∧
    fieldOf "changed" "propagateShared" [recordSame, isOp, anyBlocked, inSource, ident, blk] =
      some (boolV trig) := by
  cases recordSame <;> cases isOp <;> cases anyBlocked <;> cases inSource <;>
    cases ident <;> cases blk <;> exact ⟨rfl, rfl, rfl⟩

theorem cardConflict_spec (blk ident : Bool) :
    fieldOf "cardIsConflict" "cardConflict" [blk, ident] = some (boolV (blk && !ident)) := by
  cases blk <;> cases ident <;> rfl

theorem admitMerge_spec (hasConflicts skipConflicts : Bool) :
    (runEv "admitMerge" [hasConflicts, skipConflicts]).2 = (!hasConflicts || skipConflicts) := by
  cases hasConflicts <;> cases skipConflicts <;> rfl

theorem selectCard_spec (ident blk : Bool) :
    fieldOf "cardAction" "selectCard" [ident, blk] =
      some (enumV (if ident then 0 else if blk then 1 else 2)) ∧
    fieldOf "keepDefaulted" "selectCard" [ident, blk] =
      some (boolV (!ident && !blk)) := by
  cases ident <;> cases blk <;> exact ⟨rfl, rfl⟩

theorem selectRecord_spec (same diff isOp anyBlocked hasOwners anyAddedOrAbsent : Bool) :
    fieldOf "recordAction" "selectRecord" [same, diff, isOp, anyBlocked, hasOwners, anyAddedOrAbsent] =
      some (enumV (if same || diff then 1
        else if !isOp && anyBlocked then 1
        else if !hasOwners || anyAddedOrAbsent then 0 else 1)) := by
  cases same <;> cases diff <;> cases isOp <;> cases anyBlocked <;>
    cases hasOwners <;> cases anyAddedOrAbsent <;> rfl

/-! ## Graph-level merge closure model directly invoking the `BoardImport` kernel -/

def boolField (field name : String) (args : List Bool) : Bool :=
  match fieldOf field name args with
  | some (.scalar (.bool b)) => b
  | _ => false

def enumField (field name : String) (args : List Bool) : Nat :=
  match fieldOf field name args with
  | some (.scalar (.enum i)) => i
  | _ => 0

/-- Arbitrary finite merge input: `C` card IDs (covering source cards, target cards,
orphan claims/blocked IDs, and removed cards referenced by records) and `R` source
control records with their resolved owner lists. -/
structure MergeInput (C R : Nat) where
  inSource : Fin C → Bool
  inTarget : Fin C → Bool
  cardFilesSame : Fin C → Bool
  targetClaim : Fin C → Bool
  targetBlocked : Fin C → Bool
  recInTarget : Fin R → Bool
  recFilesSame : Fin R → Bool
  recIsOperation : Fin R → Bool
  recOwners : Fin R → List (Fin C)

variable {C R : Nat}

def initIdentical (inp : MergeInput C R) (c : Fin C) : Bool :=
  if inp.inSource c then
    boolField "cardIdentical" "classifyCard"
      [inp.inTarget c, inp.cardFilesSame c, inp.targetClaim c, inp.targetBlocked c]
  else false

def initBlocked0 (inp : MergeInput C R) (c : Fin C) : Bool :=
  if inp.inSource c then
    boolField "cardBlocked" "classifyCard"
      [inp.inTarget c, inp.cardFilesSame c, inp.targetClaim c, inp.targetBlocked c]
  else false

def recSame (inp : MergeInput C R) (r : Fin R) : Bool :=
  boolField "recordSame" "classifyRecord" [inp.recInTarget r, inp.recFilesSame r]

def recDifferent (inp : MergeInput C R) (r : Fin R) : Bool :=
  boolField "recordDifferent" "classifyRecord" [inp.recInTarget r, inp.recFilesSame r]

def recPropagateOwners (inp : MergeInput C R) (r : Fin R) : Bool :=
  boolField "propagateOwners" "classifyRecord" [inp.recInTarget r, inp.recFilesSame r]

/-- Direct propagation of one conflicting record's owners through `propagateDirectConflict`. -/
def applyDirectOwners (inp : MergeInput C R) :
    List (Fin C) → (Fin C → Bool) × (Fin C → Bool) → (Fin C → Bool) × (Fin C → Bool)
  | [], st => st
  | c :: cs, (ident, blk) =>
    let newIdent := boolField "cardIdentical" "propagateDirectConflict" [inp.inSource c, ident c, blk c]
    let newBlk := boolField "cardBlocked" "propagateDirectConflict" [inp.inSource c, ident c, blk c]
    applyDirectOwners inp cs
      (fun x => if x = c then newIdent else ident x,
       fun x => if x = c then newBlk else blk x)

def applyDirectRecords (inp : MergeInput C R) :
    List (Fin R) → (Fin C → Bool) × (Fin C → Bool) → (Fin C → Bool) × (Fin C → Bool)
  | [], st => st
  | r :: rs, st =>
    let st' := if recPropagateOwners inp r then applyDirectOwners inp (inp.recOwners r) st else st
    applyDirectRecords inp rs st'

def directState (inp : MergeInput C R) : (Fin C → Bool) × (Fin C → Bool) :=
  applyDirectRecords inp (List.finRange R) (initIdentical inp, initBlocked0 inp)

/-- One pass of `propagateShared` over a record's owners, directly invoking the kernel. -/
def applySharedOwners (inp : MergeInput C R) (ident : Fin C → Bool) (r : Fin R)
    (anyBlocked : Bool) : List (Fin C) → (Fin C → Bool) × Bool → (Fin C → Bool) × Bool
  | [], st => st
  | c :: cs, (blk, chg) =>
    let newBlk := boolField "cardBlocked" "propagateShared"
      [recSame inp r, inp.recIsOperation r, anyBlocked, inp.inSource c, ident c, blk c]
    let stepChg := boolField "changed" "propagateShared"
      [recSame inp r, inp.recIsOperation r, anyBlocked, inp.inSource c, ident c, blk c]
    applySharedOwners inp ident r anyBlocked cs
      (fun x => if x = c then newBlk else blk x, chg || stepChg)

def applySharedRecords (inp : MergeInput C R) (ident : Fin C → Bool) :
    List (Fin R) → (Fin C → Bool) × Bool → (Fin C → Bool) × Bool
  | [], st => st
  | r :: rs, (curBlk, curChg) =>
    let anyBlocked := (inp.recOwners r).any curBlk
    applySharedRecords inp ident rs (applySharedOwners inp ident r anyBlocked (inp.recOwners r) (curBlk, curChg))

/-- One full sweep over all `R` records matching `planImportMerge`'s closure loop. -/
def closureRound (inp : MergeInput C R) (ident : Fin C → Bool)
    (blk : Fin C → Bool) : (Fin C → Bool) × Bool :=
  applySharedRecords inp ident (List.finRange R) (blk, false)

/-- Iterates `closureRound` for `k` rounds, stopping early once `changed = false`. -/
def closureIter (k : Nat) (inp : MergeInput C R) (ident : Fin C → Bool)
    (blk : Fin C → Bool) : Fin C → Bool :=
  match k with
  | 0 => blk
  | k' + 1 =>
    let res := closureRound inp ident blk
    if res.2 then closureIter k' inp ident res.1 else res.1

/-- Fixed-point blocked map after direct conflict propagation and `C` rounds of closure. -/
def finalIdentical (inp : MergeInput C R) : Fin C → Bool := (directState inp).1
def finalBlocked (inp : MergeInput C R) : Fin C → Bool :=
  closureIter C inp (directState inp).1 (directState inp).2

def hasCardConflict (inp : MergeInput C R) (c : Fin C) : Bool :=
  boolField "cardIsConflict" "cardConflict" [finalBlocked inp c, finalIdentical inp c]

def hasAnyConflict (inp : MergeInput C R) : Bool :=
  (List.finRange R).any (recDifferent inp) || (List.finRange C).any (hasCardConflict inp)

def mergeAdmitted (inp : MergeInput C R) (skipConflicts : Bool) : Bool :=
  (runEv "admitMerge" [hasAnyConflict inp, skipConflicts]).2

def cardActionOf (inp : MergeInput C R) (c : Fin C) : Nat :=
  enumField "cardAction" "selectCard" [finalIdentical inp c, finalBlocked inp c]

def cardKeepDefaulted (inp : MergeInput C R) (c : Fin C) : Bool :=
  boolField "keepDefaulted" "selectCard" [finalIdentical inp c, finalBlocked inp c]

def cardAdded (inp : MergeInput C R) (c : Fin C) : Bool :=
  inp.inSource c && decide (cardActionOf inp c = 2)

def recordActionOf (inp : MergeInput C R) (r : Fin R) : Nat :=
  let owners := inp.recOwners r
  let anyBlocked := owners.any (finalBlocked inp)
  let hasOwners := !owners.isEmpty
  let anyAddedOrAbsent := owners.any (fun c => cardAdded inp c || (!inp.inSource c && !inp.inTarget c))
  enumField "recordAction" "selectRecord"
    [recSame inp r, recDifferent inp r, inp.recIsOperation r, anyBlocked, hasOwners, anyAddedOrAbsent]

/-! ## Helper lemmas simplifying kernel-backed accessors -/

theorem boolField_classifyCard_ident (a b c d : Bool) :
    boolField "cardIdentical" "classifyCard" [a, b, c, d] = (a && b) := by
  simp [boolField, (classifyCard_spec a b c d).1, boolV]

theorem boolField_classifyCard_blk (a b c d : Bool) :
    boolField "cardBlocked" "classifyCard" [a, b, c, d] = (if a then !b else c || d) := by
  simp [boolField, (classifyCard_spec a b c d).2, boolV]

theorem boolField_classifyRecord_diff (a b : Bool) :
    boolField "recordDifferent" "classifyRecord" [a, b] = (a && !b) := by
  simp [boolField, (classifyRecord_spec a b).2.1, boolV]

theorem boolField_classifyRecord_prop (a b : Bool) :
    boolField "propagateOwners" "classifyRecord" [a, b] = (a && !b) := by
  simp [boolField, (classifyRecord_spec a b).2.2.2, boolV]

theorem boolField_direct_ident (a b c : Bool) :
    boolField "cardIdentical" "propagateDirectConflict" [a, b, c] = b := by
  simp [boolField, (propagateDirectConflict_spec a b c).1, boolV]

theorem boolField_direct_blk (a b c : Bool) :
    boolField "cardBlocked" "propagateDirectConflict" [a, b, c] = (if a then true else c) := by
  simp [boolField, (propagateDirectConflict_spec a b c).2, boolV]

theorem boolField_shared_blk (a b c d e f : Bool) :
    boolField "cardBlocked" "propagateShared" [a, b, c, d, e, f] =
      (f || (!a && !b && c && d && !e && !f)) := by
  simp [boolField, (propagateShared_spec a b c d e f).2.1, boolV]

theorem boolField_shared_chg (a b c d e f : Bool) :
    boolField "changed" "propagateShared" [a, b, c, d, e, f] =
      (!a && !b && c && d && !e && !f) := by
  simp [boolField, (propagateShared_spec a b c d e f).2.2, boolV]

theorem boolField_cardConflict (a b : Bool) :
    boolField "cardIsConflict" "cardConflict" [a, b] = (a && !b) := by
  simp [boolField, cardConflict_spec a b, boolV]

theorem enumField_selectCard (a b : Bool) :
    enumField "cardAction" "selectCard" [a, b] = (if a then 0 else if b then 1 else 2) := by
  simp [enumField, (selectCard_spec a b).1, enumV]

theorem boolField_keepDefaulted (a b : Bool) :
    boolField "keepDefaulted" "selectCard" [a, b] = (!a && !b) := by
  simp [boolField, (selectCard_spec a b).2, boolV]

theorem enumField_selectRecord (a b c d e f : Bool) :
    enumField "recordAction" "selectRecord" [a, b, c, d, e, f] =
      (if a || b then 1 else if !c && d then 1 else if !e || f then 0 else 1) := by
  simp [enumField, selectRecord_spec a b c d e f, enumV]

/-! ## Internal direct-propagation and closure-progress lemmas -/

def leBlk (b₁ b₂ : Fin C → Bool) : Prop :=
  ∀ c : Fin C, b₁ c = true → b₂ c = true

theorem applyDirectOwners_preserves_ident (inp : MergeInput C R) (owners : List (Fin C))
    (ident blk : Fin C → Bool) :
    (applyDirectOwners inp owners (ident, blk)).1 = ident := by
  induction owners generalizing ident blk with
  | nil => rfl
  | cons c cs ih =>
    simp only [applyDirectOwners, boolField_direct_ident]
    have hfun : (fun x => if x = c then ident c else ident x) = ident := by
      funext x; split <;> simp_all
    rw [hfun]
    exact ih ident _

theorem applyDirectOwners_monotone (inp : MergeInput C R) (owners : List (Fin C))
    (ident blk : Fin C → Bool) (x : Fin C) (hx : blk x = true) :
    (applyDirectOwners inp owners (ident, blk)).2 x = true := by
  induction owners generalizing ident blk with
  | nil => exact hx
  | cons c cs ih =>
    simp only [applyDirectOwners, boolField_direct_blk]
    apply ih
    split
    · rename_i heq; subst heq; cases inp.inSource x <;> simp [hx]
    · exact hx

theorem applyDirectOwners_blocks_mem (inp : MergeInput C R) (owners : List (Fin C))
    (ident blk : Fin C → Bool) (x : Fin C) (hmem : x ∈ owners) (hsrc : inp.inSource x = true) :
    (applyDirectOwners inp owners (ident, blk)).2 x = true := by
  induction owners generalizing ident blk with
  | nil => cases hmem
  | cons c cs ih =>
    simp only [applyDirectOwners, boolField_direct_blk]
    rcases List.mem_cons.mp hmem with rfl | htail
    · exact applyDirectOwners_monotone inp cs _ _ x (by simp [hsrc])
    · exact ih _ _ htail

theorem applyDirectRecords_preserves_ident (inp : MergeInput C R) (rs : List (Fin R))
    (ident blk : Fin C → Bool) :
    (applyDirectRecords inp rs (ident, blk)).1 = ident := by
  induction rs generalizing ident blk with
  | nil => rfl
  | cons r rs ih =>
    simp only [applyDirectRecords]
    split
    · have h1 := applyDirectOwners_preserves_ident inp (inp.recOwners r) ident blk
      exact (ih _ _).trans h1
    · exact ih _ _

theorem applyDirectRecords_monotone (inp : MergeInput C R) (rs : List (Fin R))
    (ident blk : Fin C → Bool) (c : Fin C) (h : blk c = true) :
    (applyDirectRecords inp rs (ident, blk)).2 c = true := by
  induction rs generalizing ident blk with
  | nil => exact h
  | cons r rs ih =>
    simp only [applyDirectRecords]
    split
    · exact ih _ _ (applyDirectOwners_monotone inp (inp.recOwners r) ident blk c h)
    · exact ih _ _ h

theorem applyDirectRecords_blocks_mem (inp : MergeInput C R) (rs : List (Fin R))
    (ident blk : Fin C → Bool) (r : Fin R) (c : Fin C)
    (hr : r ∈ rs) (hprop : recPropagateOwners inp r = true)
    (hmem : c ∈ inp.recOwners r) (hsrc : inp.inSource c = true) :
    (applyDirectRecords inp rs (ident, blk)).2 c = true := by
  induction rs generalizing ident blk with
  | nil => cases hr
  | cons r' rs ih =>
    simp only [applyDirectRecords]
    rcases List.mem_cons.mp hr with rfl | htail
    · simp only [hprop, ↓reduceIte]
      exact applyDirectRecords_monotone inp rs _ _ c
        (applyDirectOwners_blocks_mem inp (inp.recOwners r) ident blk c hmem hsrc)
    · split
      · exact ih _ _ htail
      · exact ih _ _ htail

theorem any_monotone {owners : List (Fin C)} {b₁ b₂ : Fin C → Bool}
    (hle : leBlk b₁ b₂) (h : owners.any b₁ = true) : owners.any b₂ = true := by
  rw [List.any_eq_true] at h ⊢
  obtain ⟨c, hc, hb⟩ := h
  exact ⟨c, hc, hle c hb⟩

theorem applySharedOwners_inflationary (inp : MergeInput C R) (ident : Fin C → Bool)
    (r : Fin R) (anyB : Bool) (owners : List (Fin C)) (blk : Fin C → Bool) (chg : Bool) :
    leBlk blk (applySharedOwners inp ident r anyB owners (blk, chg)).1 := by
  induction owners generalizing blk chg with
  | nil => intro c hc; exact hc
  | cons c cs ih =>
    simp only [applySharedOwners, boolField_shared_blk]
    intro x hx
    apply ih
    split
    · rename_i heq; subst heq; simp [hx]
    · exact hx

theorem applySharedOwners_monotone (inp : MergeInput C R) (ident : Fin C → Bool)
    (r : Fin R) (any₁ any₂ : Bool) (hany : any₁ = true → any₂ = true)
    (owners : List (Fin C)) (b₁ b₂ : Fin C → Bool) (hle : leBlk b₁ b₂) (c₁ c₂ : Bool) :
    leBlk (applySharedOwners inp ident r any₁ owners (b₁, c₁)).1
          (applySharedOwners inp ident r any₂ owners (b₂, c₂)).1 := by
  induction owners generalizing b₁ b₂ c₁ c₂ with
  | nil => exact hle
  | cons c cs ih =>
    simp only [applySharedOwners, boolField_shared_blk]
    apply ih
    intro x hx
    dsimp only at hx ⊢
    split at hx
    · rename_i heq; subst heq
      simp only [↓reduceIte]
      cases h1 : b₁ x with
      | true => rw [hle x h1]; simp
      | false =>
        simp only [h1, Bool.false_or, Bool.and_eq_true, Bool.not_eq_true'] at hx
        obtain ⟨⟨⟨⟨⟨hns, hno⟩, ha1⟩, hsrc⟩, hni⟩, _⟩ := hx
        cases h2 : b₂ x with
        | true => simp
        | false => simp [hns, hno, hany ha1, hsrc, hni]
    · rename_i hne
      simp only [hne, ↓reduceIte]
      exact hle x hx

theorem applySharedRecords_inflationary (inp : MergeInput C R) (ident : Fin C → Bool)
    (rs : List (Fin R)) (blk : Fin C → Bool) (chg : Bool) :
    leBlk blk (applySharedRecords inp ident rs (blk, chg)).1 := by
  induction rs generalizing blk chg with
  | nil => intro c hc; exact hc
  | cons r rs ih =>
    simp only [applySharedRecords]
    intro c hc
    exact ih _ _ c (applySharedOwners_inflationary inp ident r _ _ blk chg c hc)

theorem applySharedRecords_monotone (inp : MergeInput C R) (ident : Fin C → Bool)
    (rs : List (Fin R)) (b₁ b₂ : Fin C → Bool) (hle : leBlk b₁ b₂) (c₁ c₂ : Bool) :
    leBlk (applySharedRecords inp ident rs (b₁, c₁)).1
          (applySharedRecords inp ident rs (b₂, c₂)).1 := by
  induction rs generalizing b₁ b₂ c₁ c₂ with
  | nil => exact hle
  | cons r rs ih =>
    simp only [applySharedRecords]
    exact ih _ _ (applySharedOwners_monotone inp ident r _ _ (any_monotone hle) _ _ _ hle _ _) _ _

private def countList (l : List (Fin C)) (b : Fin C → Bool) : Nat :=
  (l.filter b).length

def blockedCount (b : Fin C → Bool) : Nat :=
  countList (List.finRange C) b

theorem blockedCount_le (b : Fin C → Bool) : blockedCount b ≤ C := by
  unfold blockedCount countList
  have h1 := List.length_filter_le b (List.finRange C)
  simpa using h1

private theorem countList_mono (l : List (Fin C)) {b₁ b₂ : Fin C → Bool} (h : leBlk b₁ b₂) :
    countList l b₁ ≤ countList l b₂ := by
  induction l with
  | nil => exact Nat.le_refl 0
  | cons x xs ih =>
    unfold countList at ih ⊢
    simp only [List.filter_cons]
    cases hb1 : b₁ x with
    | false =>
      cases b₂ x <;> simp <;> omega
    | true =>
      rw [h x hb1]; simp; omega

private theorem countList_flip_gt (l : List (Fin C)) (c : Fin C) (hmem : c ∈ l)
    (b : Fin C → Bool) (hfalse : b c = false) :
    countList l b < countList l (fun x => if x = c then true else b x) := by
  induction l with
  | nil => cases hmem
  | cons x xs ih =>
    unfold countList at ih ⊢
    simp only [List.filter_cons]
    rcases List.mem_cons.mp hmem with rfl | htail
    · simp only [hfalse, Bool.false_eq_true, ↓reduceIte, List.length_cons]
      have hmono := countList_mono xs (b₁ := b) (b₂ := fun y => if y = c then true else b y) (by
        intro y hy; dsimp only; split <;> simp [hy])
      unfold countList at hmono; omega
    · have hlt := ih htail
      by_cases hxc : x = c
      · subst hxc
        simp only [hfalse, Bool.false_eq_true, ↓reduceIte, List.length_cons]
        omega
      · simp only [hxc, ↓reduceIte]
        cases hbx : b x with
        | true => simp only [↓reduceIte, List.length_cons]; omega
        | false => simp only [Bool.false_eq_true, ↓reduceIte]; omega

private theorem blockedCount_mono {b₁ b₂ : Fin C → Bool} (h : leBlk b₁ b₂) :
    blockedCount b₁ ≤ blockedCount b₂ :=
  countList_mono (List.finRange C) h

private theorem blockedCount_flip_gt (c : Fin C) (b : Fin C → Bool) (hfalse : b c = false) :
    blockedCount b < blockedCount (fun x => if x = c then true else b x) :=
  countList_flip_gt (List.finRange C) c (List.mem_finRange c) b hfalse

theorem applySharedOwners_progress (inp : MergeInput C R) (ident : Fin C → Bool)
    (r : Fin R) (anyB : Bool) (owners : List (Fin C)) (blk : Fin C → Bool) (chg : Bool) :
    let res := applySharedOwners inp ident r anyB owners (blk, chg)
    (chg = false → res.2 = true → blockedCount blk < blockedCount res.1) ∧
    (res.2 = false → res.1 = blk ∧ chg = false) ∧
    (chg = true → res.2 = true) := by
  induction owners generalizing blk chg with
  | nil => simp [applySharedOwners]
  | cons c cs ih =>
    simp only [applySharedOwners, boolField_shared_blk, boolField_shared_chg]
    let trig := !recSame inp r && !inp.recIsOperation r && anyB && inp.inSource c && !ident c && !blk c
    let blk1 : Fin C → Bool := fun x => if x = c then (blk c || trig) else blk x
    let chg1 : Bool := chg || trig
    obtain ⟨hgt, hnoop, hstay⟩ := ih blk1 chg1
    have hle1 : leBlk blk blk1 := by
      intro x hx; simp only [blk1]; split
      · rename_i heq; subst heq; simp [hx]
      · exact hx
    have hcount1 : blockedCount blk ≤ blockedCount blk1 := blockedCount_mono hle1
    refine ⟨?_, ?_, ?_⟩
    · intro hchgF hresT
      cases ht : trig with
      | false =>
        have hchg1F : chg1 = false := by simp [chg1, hchgF, ht]
        exact Nat.lt_of_le_of_lt hcount1 (hgt hchg1F hresT)
      | true =>
        have hblkF : blk c = false := by
          simp only [trig, Bool.and_eq_true, Bool.not_eq_true'] at ht; exact ht.2
        have hblk1eq : blk1 = (fun x => if x = c then true else blk x) := by
          funext x; simp only [blk1, ht, Bool.or_true]
        have hstrict : blockedCount blk < blockedCount blk1 := by
          rw [hblk1eq]; exact blockedCount_flip_gt c blk hblkF
        have hmono2 : blockedCount blk1 ≤ blockedCount (applySharedOwners inp ident r anyB cs (blk1, chg1)).1 :=
          blockedCount_mono (applySharedOwners_inflationary inp ident r anyB cs blk1 chg1)
        exact Nat.lt_of_lt_of_le hstrict hmono2
    · intro hresF
      obtain ⟨heq1, hchg1F⟩ := hnoop hresF
      have hchgF : chg = false := by simp only [chg1, Bool.or_eq_false_iff] at hchg1F; exact hchg1F.1
      have htF : trig = false := by simp only [chg1, Bool.or_eq_false_iff] at hchg1F; exact hchg1F.2
      have hblk1eq : blk1 = blk := by
        funext x; simp only [blk1, htF, Bool.or_false]; split <;> simp_all
      exact ⟨heq1.trans hblk1eq, hchgF⟩
    · intro hchgT
      exact hstay (by simp [chg1, hchgT])

theorem applySharedRecords_progress (inp : MergeInput C R) (ident : Fin C → Bool)
    (rs : List (Fin R)) (blk : Fin C → Bool) (chg : Bool) :
    let res := applySharedRecords inp ident rs (blk, chg)
    (chg = false → res.2 = true → blockedCount blk < blockedCount res.1) ∧
    (res.2 = false → res.1 = blk ∧ chg = false) ∧
    (chg = true → res.2 = true) := by
  induction rs generalizing blk chg with
  | nil => simp [applySharedRecords]
  | cons r rs ih =>
    simp only [applySharedRecords]
    let step := applySharedOwners inp ident r ((inp.recOwners r).any blk) (inp.recOwners r) (blk, chg)
    obtain ⟨h1, h2, h3⟩ := applySharedOwners_progress inp ident r ((inp.recOwners r).any blk) (inp.recOwners r) blk chg
    obtain ⟨ih1, ih2, ih3⟩ := ih step.1 step.2
    have hcountStep : blockedCount blk ≤ blockedCount step.1 :=
      blockedCount_mono (applySharedOwners_inflationary inp ident r _ _ blk chg)
    have hcountRest : blockedCount step.1 ≤ blockedCount (applySharedRecords inp ident rs step).1 :=
      blockedCount_mono (applySharedRecords_inflationary inp ident rs step.1 step.2)
    refine ⟨?_, ?_, ?_⟩
    · intro hchgF hresT
      cases hs : step.2 with
      | true => exact Nat.lt_of_lt_of_le (h1 hchgF hs) hcountRest
      | false => exact Nat.lt_of_le_of_lt hcountStep (ih1 hs hresT)
    · intro hresF
      obtain ⟨heqR, hsF⟩ := ih2 hresF
      obtain ⟨heqS, hchgF⟩ := h2 hsF
      exact ⟨heqR.trans heqS, hchgF⟩
    · intro hchgT
      exact ih3 (h3 hchgT)

theorem closureRound_progress (inp : MergeInput C R) (ident blk : Fin C → Bool) :
    let res := closureRound inp ident blk
    (res.2 = true → blockedCount blk < blockedCount res.1) ∧
    (res.2 = false → res.1 = blk) := by
  obtain ⟨h1, h2, _⟩ := applySharedRecords_progress inp ident (List.finRange R) blk false
  exact ⟨h1 rfl, fun hf => (h2 hf).1⟩

theorem closureIter_fixpoint (k : Nat) (inp : MergeInput C R) (ident blk : Fin C → Bool)
    (hroom : C - blockedCount blk ≤ k) :
    (closureRound inp ident (closureIter k inp ident blk)).2 = false := by
  induction k generalizing blk with
  | zero =>
    have hle := blockedCount_le blk
    have hfull : blockedCount blk = C := by omega
    cases hc : (closureRound inp ident blk).2 with
    | false => exact hc
    | true =>
      have hgt := (closureRound_progress inp ident blk).1 hc
      have hle' := blockedCount_le (closureRound inp ident blk).1
      omega
  | succ k' ih =>
    unfold closureIter
    cases hc : (closureRound inp ident blk).2 with
    | false =>
      simp only [hc, Bool.false_eq_true, ↓reduceIte]
      have heq := (closureRound_progress inp ident blk).2 hc
      rw [heq]; exact hc
    | true =>
      simp only [hc, ↓reduceIte]
      have hgt := (closureRound_progress inp ident blk).1 hc
      exact ih (closureRound inp ident blk).1 (by omega)

theorem closureIter_inflationary (k : Nat) (inp : MergeInput C R) (ident blk : Fin C → Bool) :
    leBlk blk (closureIter k inp ident blk) := by
  induction k generalizing blk with
  | zero => intro c hc; exact hc
  | succ k' ih =>
    unfold closureIter
    cases hc : (closureRound inp ident blk).2 with
    | true =>
      simp only [hc, ↓reduceIte]
      intro c hbc
      exact ih (closureRound inp ident blk).1 c (applySharedRecords_inflationary inp ident (List.finRange R) blk false c hbc)
    | false =>
      simp only [hc, Bool.false_eq_true, ↓reduceIte]
      intro c hbc
      exact applySharedRecords_inflationary inp ident (List.finRange R) blk false c hbc

theorem applySharedOwners_no_change_mem (inp : MergeInput C R) (ident : Fin C → Bool)
    (r : Fin R) (anyB : Bool) (owners : List (Fin C)) (blk : Fin C → Bool)
    (hno : (applySharedOwners inp ident r anyB owners (blk, false)).2 = false)
    (v : Fin C) (hv : v ∈ owners) :
    (!recSame inp r && !inp.recIsOperation r && anyB && inp.inSource v && !ident v && !blk v) = false := by
  induction owners generalizing blk with
  | nil => cases hv
  | cons c cs ih =>
    simp only [applySharedOwners, boolField_shared_blk, boolField_shared_chg, Bool.false_or] at hno
    let trig := !recSame inp r && !inp.recIsOperation r && anyB && inp.inSource c && !ident c && !blk c
    let blk1 : Fin C → Bool := fun x => if x = c then (blk c || trig) else blk x
    obtain ⟨_, hchg1F⟩ := (applySharedOwners_progress inp ident r anyB cs blk1 trig).2.1 hno
    have hblk1eq : blk1 = blk := by
      funext x; simp only [blk1, hchg1F, Bool.or_false]; split <;> simp_all
    rcases List.mem_cons.mp hv with rfl | htail
    · exact hchg1F
    · change (applySharedOwners inp ident r anyB cs (blk1, trig)).2 = false at hno
      rw [hblk1eq, hchg1F] at hno
      exact ih blk hno htail

theorem applySharedRecords_no_change_rec (inp : MergeInput C R) (ident : Fin C → Bool)
    (rs : List (Fin R)) (blk : Fin C → Bool)
    (hno : (applySharedRecords inp ident rs (blk, false)).2 = false)
    (r : Fin R) (hr : r ∈ rs) (v : Fin C) (hv : v ∈ inp.recOwners r) :
    (!recSame inp r && !inp.recIsOperation r && (inp.recOwners r).any blk &&
      inp.inSource v && !ident v && !blk v) = false := by
  induction rs generalizing blk with
  | nil => cases hr
  | cons r' rs ih =>
    simp only [applySharedRecords] at hno
    let step := applySharedOwners inp ident r' ((inp.recOwners r').any blk) (inp.recOwners r') (blk, false)
    obtain ⟨_, hstepF⟩ := (applySharedRecords_progress inp ident rs step.1 step.2).2.1 hno
    have hbeq : step.1 = blk := ((applySharedOwners_progress inp ident r' _ _ blk false).2.1 hstepF).1
    rcases List.mem_cons.mp hr with rfl | htail
    · exact applySharedOwners_no_change_mem inp ident r ((inp.recOwners r).any blk) (inp.recOwners r) blk hstepF v hv
    · have hst : step = (blk, false) := Prod.ext hbeq hstepF
      change (applySharedRecords inp ident rs step).2 = false at hno
      rw [hst] at hno
      exact ih blk hno htail

/-! ## Arbitrary per-round traversal schedules and confluence (Go map iteration) -/

/-- A per-round traversal schedule is complete when every round visits every
record in `Fin R` in any order (modeling Go's randomized map iteration across
the direct-conflict pass and each round of the closure loop). -/
def CompleteSchedule (R : Nat) (sched : Nat → List (Fin R)) : Prop :=
  ∀ round (r : Fin R), r ∈ sched round

def directStateWith (inp : MergeInput C R) (rs : List (Fin R)) :
    (Fin C → Bool) × (Fin C → Bool) :=
  applyDirectRecords inp rs (initIdentical inp, initBlocked0 inp)

def closureRoundWith (inp : MergeInput C R) (ident : Fin C → Bool)
    (rs : List (Fin R)) (blk : Fin C → Bool) : (Fin C → Bool) × Bool :=
  applySharedRecords inp ident rs (blk, false)

def closureIterWith (sched : Nat → List (Fin R)) :
    Nat → Nat → MergeInput C R → (Fin C → Bool) → (Fin C → Bool) → Fin C → Bool
  | _, 0, _, _, blk => blk
  | round, k' + 1, inp, ident, blk =>
    let res := closureRoundWith inp ident (sched round) blk
    if res.2 then closureIterWith sched (round + 1) k' inp ident res.1 else res.1

/-- Semantic fixed-point completeness predicate for a blocked map `blk`. -/
def IsClosed (inp : MergeInput C R) (ident blk : Fin C → Bool) : Prop :=
  ∀ (r : Fin R) (u v : Fin C),
    recSame inp r = false →
    inp.recIsOperation r = false →
    u ∈ inp.recOwners r →
    v ∈ inp.recOwners r →
    blk u = true →
    inp.inSource v = true →
    blk v = true ∨ ident v = true

private theorem applyDirectOwners_iff (inp : MergeInput C R) (owners : List (Fin C))
    (ident blk : Fin C → Bool) (c : Fin C) :
    (applyDirectOwners inp owners (ident, blk)).2 c = true ↔
      blk c = true ∨ (c ∈ owners ∧ inp.inSource c = true) := by
  induction owners generalizing ident blk with
  | nil => simp [applyDirectOwners]
  | cons o os ih =>
    simp only [applyDirectOwners, boolField_direct_ident, boolField_direct_blk]
    rw [ih]
    constructor
    · intro h
      rcases h with h1 | ⟨hmem, hsrc⟩
      · by_cases hco : c = o
        · subst hco
          simp only [↓reduceIte] at h1
          cases hs : inp.inSource c with
          | true => exact Or.inr ⟨List.mem_cons_self, rfl⟩
          | false => simp [hs] at h1; exact Or.inl h1
        · simp [hco] at h1; exact Or.inl h1
      · exact Or.inr ⟨List.mem_cons_of_mem o hmem, hsrc⟩
    · intro h
      rcases h with hblk | ⟨hmem, hsrc⟩
      · left
        by_cases hco : c = o
        · subst hco; simp only [↓reduceIte]; cases inp.inSource c <;> simp [hblk]
        · simp [hco, hblk]
      · rcases List.mem_cons.mp hmem with rfl | htail
        · left; simp [hsrc]
        · exact Or.inr ⟨htail, hsrc⟩

private theorem applyDirectRecords_iff (inp : MergeInput C R) (rs : List (Fin R))
    (ident blk : Fin C → Bool) (c : Fin C) :
    (applyDirectRecords inp rs (ident, blk)).2 c = true ↔
      blk c = true ∨
        ∃ r ∈ rs, recPropagateOwners inp r = true ∧ c ∈ inp.recOwners r ∧ inp.inSource c = true := by
  induction rs generalizing ident blk with
  | nil => simp [applyDirectRecords]
  | cons r rs ih =>
    simp only [applyDirectRecords]
    cases hp : recPropagateOwners inp r with
    | false =>
      simp only [Bool.false_eq_true, ↓reduceIte]
      rw [ih]
      constructor
      · intro h; rcases h with hb | ⟨r', hr', hpr', hm, hs⟩
        · exact Or.inl hb
        · exact Or.inr ⟨r', List.mem_cons_of_mem r hr', hpr', hm, hs⟩
      · intro h; rcases h with hb | ⟨r', hr', hpr', hm, hs⟩
        · exact Or.inl hb
        · rcases List.mem_cons.mp hr' with rfl | htail
          · rw [hp] at hpr'; cases hpr'
          · exact Or.inr ⟨r', htail, hpr', hm, hs⟩
    | true =>
      simp only [↓reduceIte]
      let st := applyDirectOwners inp (inp.recOwners r) (ident, blk)
      have hfst : st.1 = ident := applyDirectOwners_preserves_ident inp (inp.recOwners r) ident blk
      have hst : st = (st.1, st.2) := Prod.eta st
      rw [show applyDirectOwners inp (inp.recOwners r) (ident, blk) = (st.1, st.2) from hst, ih,
        applyDirectOwners_iff]
      constructor
      · intro h; rcases h with (hb | ⟨hm, hs⟩) | ⟨r', hr', hpr', hm, hs⟩
        · exact Or.inl hb
        · exact Or.inr ⟨r, List.mem_cons_self, hp, hm, hs⟩
        · exact Or.inr ⟨r', List.mem_cons_of_mem r hr', hpr', hm, hs⟩
      · intro h; rcases h with hb | ⟨r', hr', hpr', hm, hs⟩
        · exact Or.inl (Or.inl hb)
        · rcases List.mem_cons.mp hr' with rfl | htail
          · exact Or.inl (Or.inr ⟨hm, hs⟩)
          · exact Or.inr ⟨r', htail, hpr', hm, hs⟩

theorem directStateWith_eq_directState (inp : MergeInput C R) (rs : List (Fin R))
    (hfull : ∀ r : Fin R, r ∈ rs) :
    directStateWith inp rs = directState inp := by
  unfold directStateWith directState
  apply Prod.ext
  · rw [applyDirectRecords_preserves_ident, applyDirectRecords_preserves_ident]
  · funext c
    apply Bool.eq_iff_iff.mpr
    rw [applyDirectRecords_iff, applyDirectRecords_iff]
    constructor
    · intro h; rcases h with hb | ⟨r, _, hpr, hm, hs⟩
      · exact Or.inl hb
      · exact Or.inr ⟨r, List.mem_finRange r, hpr, hm, hs⟩
    · intro h; rcases h with hb | ⟨r, _, hpr, hm, hs⟩
      · exact Or.inl hb
      · exact Or.inr ⟨r, hfull r, hpr, hm, hs⟩

theorem applySharedOwners_closed_invariant (inp : MergeInput C R) (ident blk : Fin C → Bool)
    (hclosed : IsClosed inp ident blk) (r : Fin R) (owners : List (Fin C))
    (hsub : ∀ v ∈ owners, v ∈ inp.recOwners r) (chg : Bool) :
    applySharedOwners inp ident r ((inp.recOwners r).any blk) owners (blk, chg) = (blk, chg) := by
  induction owners with
  | nil => rfl
  | cons v vs ih =>
    simp only [applySharedOwners, boolField_shared_blk, boolField_shared_chg]
    have hvmem : v ∈ inp.recOwners r := hsub v List.mem_cons_self
    have htrig : (!recSame inp r && !inp.recIsOperation r && (inp.recOwners r).any blk &&
        inp.inSource v && !ident v && !blk v) = false := by
      cases hs : recSame inp r <;> cases ho : inp.recIsOperation r <;>
        cases ha : (inp.recOwners r).any blk <;> cases hsrc : inp.inSource v <;>
        cases hi : ident v <;> cases hb : blk v <;> simp
      obtain ⟨u, hu, hublk⟩ := List.any_eq_true.mp ha
      rcases hclosed r u v hs ho hu hvmem hublk hsrc with hbv | hiv
      · rw [hb] at hbv; cases hbv
      · rw [hi] at hiv; cases hiv
    have hfn : (fun x => if x = v then (blk v || (!recSame inp r && !inp.recIsOperation r &&
        (inp.recOwners r).any blk && inp.inSource v && !ident v && !blk v)) else blk x) = blk := by
      funext x; rw [htrig, Bool.or_false]; split <;> simp_all
    rw [hfn, htrig, Bool.or_false]
    exact ih (fun w hw => hsub w (List.mem_cons_of_mem v hw))

theorem applySharedRecords_closed_invariant (inp : MergeInput C R) (ident blk : Fin C → Bool)
    (hclosed : IsClosed inp ident blk) (rs : List (Fin R)) (chg : Bool) :
    applySharedRecords inp ident rs (blk, chg) = (blk, chg) := by
  induction rs with
  | nil => rfl
  | cons r rs ih =>
    simp only [applySharedRecords]
    rw [applySharedOwners_closed_invariant inp ident blk hclosed r (inp.recOwners r) (fun _ h => h) chg]
    exact ih

theorem closed_of_complete_no_change (inp : MergeInput C R) (ident blk : Fin C → Bool)
    (rs : List (Fin R)) (hfull : ∀ r : Fin R, r ∈ rs)
    (hno : (closureRoundWith inp ident rs blk).2 = false) :
    IsClosed inp ident blk := by
  intro r u v hnsame hnop hu hv hublk hvsrc
  have hnc := applySharedRecords_no_change_rec inp ident rs blk hno r (hfull r) v hv
  have hany : (inp.recOwners r).any blk = true := List.any_eq_true.mpr ⟨u, hu, hublk⟩
  cases hbv : blk v with
  | true => exact Or.inl rfl
  | false =>
    cases hiv : ident v with
    | true => exact Or.inr rfl
    | false => simp [hnsame, hnop, hany, hvsrc, hiv, hbv] at hnc

theorem closureIterWith_inflationary (sched : Nat → List (Fin R)) (round k : Nat)
    (inp : MergeInput C R) (ident blk : Fin C → Bool) :
    leBlk blk (closureIterWith sched round k inp ident blk) := by
  induction k generalizing round blk with
  | zero => intro c hc; exact hc
  | succ k' ih =>
    unfold closureIterWith
    cases hc : (closureRoundWith inp ident (sched round) blk).2 with
    | true =>
      simp only [hc, ↓reduceIte]
      intro c hbc
      exact ih (round + 1) _ c (applySharedRecords_inflationary inp ident (sched round) blk false c hbc)
    | false =>
      simp only [hc, Bool.false_eq_true, ↓reduceIte]
      intro c hbc
      exact applySharedRecords_inflationary inp ident (sched round) blk false c hbc

theorem closureIterWith_le_closed (sched : Nat → List (Fin R)) (round k : Nat)
    (inp : MergeInput C R) (ident blk f : Fin C → Bool)
    (hclosed : IsClosed inp ident f) (hle : leBlk blk f) :
    leBlk (closureIterWith sched round k inp ident blk) f := by
  induction k generalizing round blk with
  | zero => exact hle
  | succ k' ih =>
    unfold closureIterWith
    have hstepLe : leBlk (closureRoundWith inp ident (sched round) blk).1 f := by
      intro c hc
      have hm := applySharedRecords_monotone inp ident (sched round) blk f hle false false c hc
      rw [applySharedRecords_closed_invariant inp ident f hclosed (sched round) false] at hm
      exact hm
    cases hc : (closureRoundWith inp ident (sched round) blk).2 with
    | true =>
      simp only [hc, ↓reduceIte]
      exact ih (round + 1) _ hstepLe
    | false =>
      simp only [hc, Bool.false_eq_true, ↓reduceIte]
      exact hstepLe

theorem closureIterWith_isClosed (sched : Nat → List (Fin R)) (hfull : CompleteSchedule R sched)
    (round k : Nat) (inp : MergeInput C R) (ident blk : Fin C → Bool)
    (hroom : C - blockedCount blk ≤ k) :
    IsClosed inp ident (closureIterWith sched round k inp ident blk) := by
  induction k generalizing round blk with
  | zero =>
    have hle := blockedCount_le blk
    cases hc : (closureRoundWith inp ident (sched round) blk).2 with
    | false => exact closed_of_complete_no_change inp ident blk (sched round) (hfull round) hc
    | true =>
      have hgt : blockedCount blk < blockedCount (closureRoundWith inp ident (sched round) blk).1 :=
        (applySharedRecords_progress inp ident (sched round) blk false).1 rfl hc
      have hle' := blockedCount_le (closureRoundWith inp ident (sched round) blk).1
      omega
  | succ k' ih =>
    unfold closureIterWith
    cases hc : (closureRoundWith inp ident (sched round) blk).2 with
    | false =>
      simp only [hc, Bool.false_eq_true, ↓reduceIte]
      have heq : (closureRoundWith inp ident (sched round) blk).1 = blk :=
        ((applySharedRecords_progress inp ident (sched round) blk false).2.1 hc).1
      rw [heq]
      exact closed_of_complete_no_change inp ident blk (sched round) (hfull round) hc
    | true =>
      simp only [hc, ↓reduceIte]
      have hgt : blockedCount blk < blockedCount (closureRoundWith inp ident (sched round) blk).1 :=
        (applySharedRecords_progress inp ident (sched round) blk false).1 rfl hc
      exact ih (round + 1) (closureRoundWith inp ident (sched round) blk).1 (by omega)

end KanderFormal.Proofs.BoardImport
