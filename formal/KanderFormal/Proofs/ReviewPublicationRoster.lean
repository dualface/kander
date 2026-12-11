import KanderFormal.Proofs.RosterAssembly

/-
Persisted publication roster-part storage and assembly model bridging
`internal/server/publication_roster.go` (`storePublicationPart`,
`readPublicationRoster`) with the verified `RosterAssembly` kernel.
-/
namespace KanderFormal.Proofs.ReviewPublicationProgress

open KanderFormal
open KanderFormal.Proofs.RosterAssembly

/-- Roster binding matching `api.PublicationRosterBinding`. -/
structure RosterBinding where
  digest : Nat
  count : Nat
  deriving DecidableEq

/-- Persisted roster part matching `api.PublicationRosterPart` stored below
`publication-rosters/<pubID>/<clientID>/<binding.digest>/<index>.json`. -/
structure StoredRosterPart where
  pubID : Nat
  clientID : Nat
  binding : RosterBinding
  index : Nat
  members : List VersionedMember
  deriving DecidableEq

/-- Persisted roster-part storage keyed by `(pubID, clientID, binding.digest, index)`. -/
abbrev RosterStore := Nat → Nat → Nat → Nat → Option StoredRosterPart

/-- Empty roster-part store before any client uploads parts. -/
def emptyRosterStore : RosterStore := fun _ _ _ _ => none

/-- Functional update of one slot in `RosterStore`. -/
def storePut (store : RosterStore) (pubID clientID digest idx : Nat) (part : StoredRosterPart) : RosterStore :=
  fun p c d i => if p = pubID ∧ c = clientID ∧ d = digest ∧ i = idx then some part else store p c d i

/-- Deterministic digest function modeling `api.PublicationRosterDigest`. -/
abbrev RosterDigestFn := Nat → Nat → Nat → List VersionedMember → Nat

/-- Production `RosterAssembly` check helper for publication roster pages. -/
def rosterCheck (event : String) (facts : List Bool) : Bool :=
  (run Machines.RosterAssembly.rosterAssemblyMachine (fun _ => Machines.RosterAssembly.limit + 1)
    [] ⟨event, facts.map boolV⟩).2

theorem roster_publicationPage_true (size inRange last full : Bool) :
    rosterCheck "publicationPage" [size, inRange, last, full] = (size && inRange && (last || full)) := by
  cases size <;> cases inRange <;> cases last <;> cases full <;> rfl

theorem roster_partBinding_true (index count subject : Bool) :
    rosterCheck "partBinding" [index, count, subject] = (index && count && subject) := by
  cases index <;> cases count <;> cases subject <;> rfl

theorem roster_material_true (digest : Bool) :
    rosterCheck "material" [digest] = digest := by
  cases digest <;> rfl

theorem roster_repeat_true (stored identical : Bool) :
    rosterCheck "repeat" [stored, identical] = (stored && identical) := by
  cases stored <;> cases identical <;> rfl

/-- Exact model of the persisted page-read loop in
`internal/server/publication_roster.go` (`readPublicationRoster`), checking
presence and `RosterAssembly.partBinding` for each page `idx .. idx + remaining - 1`. -/
def assemblePartsFrom (store : RosterStore) (pubID clientID : Nat) (binding : RosterBinding) :
    Nat → Nat → Option (List VersionedMember)
  | _, 0 => some []
  | idx, remaining + 1 =>
    match store pubID clientID binding.digest idx with
    | none => none
    | some part =>
      let boundOk :=
        decide (part.pubID = pubID ∧ part.clientID = clientID) &&
        rosterCheck "partBinding"
          [decide (part.index = idx), decide (part.binding.count = binding.count),
           decide (part.binding.digest = binding.digest)]
      if boundOk then
        match assemblePartsFrom store pubID clientID binding (idx + 1) remaining with
        | none => none
        | some rest => some (part.members ++ rest)
      else none

/-- Exact model of `readPublicationRoster`: reads all persisted pages `0 .. count - 1`,
verifies `partBinding` on each page, concatenates `members`, and verifies
`RosterAssembly.material` against `rosterDigest`. -/
def readPublicationRosterModel (store : RosterStore) (pubID clientID op materialDigest : Nat)
    (binding : RosterBinding) (rosterDigest : RosterDigestFn) : Option (List VersionedMember) :=
  if binding.count = 0 then none
  else
    match assemblePartsFrom store pubID clientID binding 0 binding.count with
    | none => none
    | some members =>
      if rosterCheck "material" [decide (rosterDigest pubID op materialDigest members = binding.digest)]
      then some members
      else none

/-- Canonical fixed-size slicing of a member list into pages of at most `limit` (256). -/
def splitPages (xs : List VersionedMember) : List (List VersionedMember) :=
  if _h : xs = [] then []
  else xs.take Machines.RosterAssembly.limit :: splitPages (xs.drop Machines.RosterAssembly.limit)
termination_by xs.length
decreasing_by
  have hpos : 0 < xs.length := List.length_pos_iff.mpr _h
  rw [List.length_drop]
  unfold Machines.RosterAssembly.limit
  omega

theorem splitPages_flatten (xs : List VersionedMember) : (splitPages xs).flatten = xs := by
  by_cases h : xs = []
  · subst h; simp [splitPages]
  · rw [splitPages]; simp only [h, ↓reduceDIte, List.flatten_cons]
    rw [splitPages_flatten (xs.drop Machines.RosterAssembly.limit), List.take_append_drop]
termination_by xs.length
decreasing_by
  have _hpos : 0 < xs.length := List.length_pos_iff.mpr h
  rw [List.length_drop]
  unfold Machines.RosterAssembly.limit
  omega

theorem splitPages_ne_nil {xs : List VersionedMember} (h : xs ≠ []) : splitPages xs ≠ [] := by
  unfold splitPages
  simp [h]

theorem splitPages_page_props (xs : List VersionedMember) :
    ∀ i (hi : i < (splitPages xs).length),
      let page := (splitPages xs)[i]
      0 < page.length ∧ page.length ≤ Machines.RosterAssembly.limit ∧
      (i + 1 < (splitPages xs).length → page.length = Machines.RosterAssembly.limit) := by
  by_cases h : xs = []
  · subst h; intro i hi; simp [splitPages] at hi
  · rw [splitPages]; simp only [h, ↓reduceDIte]
    have hpos : 0 < xs.length := List.length_pos_iff.mpr h
    intro i hi
    cases i with
    | zero =>
      simp only [List.getElem_cons_zero, List.length_take]
      refine ⟨Nat.lt_min.mpr ⟨by decide, hpos⟩, Nat.min_le_left _ _, ?_⟩
      intro hmore
      simp only [List.length_cons] at hmore
      have hdrop_ne : xs.drop Machines.RosterAssembly.limit ≠ [] := by
        intro hnil
        have hlen0 : (splitPages (xs.drop Machines.RosterAssembly.limit)).length = 0 := by
          rw [hnil]; simp [splitPages]
        omega
      have hle : Machines.RosterAssembly.limit ≤ xs.length := by
        by_cases hle : Machines.RosterAssembly.limit ≤ xs.length
        · exact hle
        · exfalso
          exact hdrop_ne (List.drop_eq_nil_iff.mpr (by omega))
      exact Nat.min_eq_left hle
    | succ j =>
      simp only [List.length_cons] at hi
      have hj : j < (splitPages (xs.drop Machines.RosterAssembly.limit)).length := Nat.lt_of_succ_lt_succ hi
      have ih := splitPages_page_props (xs.drop Machines.RosterAssembly.limit) j hj
      simpa only [List.getElem_cons_succ, List.length_cons, Nat.succ_lt_succ_iff] using ih
termination_by xs.length
decreasing_by
  have _hpos : 0 < xs.length := List.length_pos_iff.mpr h
  rw [List.length_drop]
  unfold Machines.RosterAssembly.limit
  omega

/-- Every page of `splitPages ms` passes `RosterAssembly.partSize` and `publicationPage`. -/
theorem splitPages_page_valid {ms : List VersionedMember} (i : Nat) (hi : i < (splitPages ms).length) :
    let page := (splitPages ms)[i]
    let sizeOk := RosterAssembly.partOK page.length 0
    sizeOk = true ∧
    rosterCheck "publicationPage"
      [sizeOk, decide (i < (splitPages ms).length), decide (i + 1 = (splitPages ms).length),
       decide (page.length = Machines.RosterAssembly.limit)] = true := by
  obtain ⟨hpos, hle, hfull⟩ := splitPages_page_props ms i hi
  have hsize : RosterAssembly.partOK (splitPages ms)[i].length 0 = true := by
    rw [RosterAssembly.part_size]
    simp [hle, hpos]
  refine ⟨hsize, ?_⟩
  rw [roster_publicationPage_true, hsize]
  by_cases hlast : i + 1 = (splitPages ms).length
  · simp [hi, hlast]
  · have hlt : i + 1 < (splitPages ms).length := by omega
    have hf := hfull hlt
    simp [hi, hlast, hf]

theorem mem_splitPages_page {ms : List VersionedMember} {i : Nat} (hi : i < (splitPages ms).length)
    {m : VersionedMember} (hm : m ∈ (splitPages ms)[i]) : m ∈ ms := by
  rw [← splitPages_flatten ms]
  exact List.mem_flatten.mpr ⟨(splitPages ms)[i], List.getElem_mem hi, hm⟩

private theorem assemblePartsFrom_missing (store : RosterStore) (pubID clientID : Nat)
    (binding : RosterBinding) :
    ∀ idx rem k, idx ≤ k → k < idx + rem →
      store pubID clientID binding.digest k = none →
      assemblePartsFrom store pubID clientID binding idx rem = none := by
  intro idx rem
  induction rem generalizing idx with
  | zero => intro k hle hlt; omega
  | succ r ih =>
    intro k hle hlt hnone
    unfold assemblePartsFrom
    by_cases heq : k = idx
    · subst heq; simp [hnone]
    · cases hs : store pubID clientID binding.digest idx with
      | none => rfl
      | some part =>
        simp only
        split
        · have hrec := ih (idx + 1) k (by omega) (by omega) hnone
          simp [hrec]
        · rfl

/-- Any missing persisted page `k < binding.count` causes `readPublicationRosterModel` to return `none`. -/
theorem missing_roster_part_blocks_assembly (store : RosterStore) (pubID clientID op materialDigest : Nat)
    (binding : RosterBinding) (rosterDigest : RosterDigestFn) {k : Nat}
    (hk : k < binding.count) (hnone : store pubID clientID binding.digest k = none) :
    readPublicationRosterModel store pubID clientID op materialDigest binding rosterDigest = none := by
  unfold readPublicationRosterModel
  have hne : binding.count ≠ 0 := by omega
  have hmiss := assemblePartsFrom_missing store pubID clientID binding 0 binding.count k (Nat.zero_le k) (by omega) hnone
  simp [hne, hmiss]

/-- A material digest mismatch causes `RosterAssembly.material` to reject the assembled roster. -/
theorem wrong_material_digest_blocks_assembly (store : RosterStore) (pubID clientID op materialDigest : Nat)
    (binding : RosterBinding) (rosterDigest : RosterDigestFn) {ms : List VersionedMember}
    (hAss : assemblePartsFrom store pubID clientID binding 0 binding.count = some ms)
    (hNe : rosterDigest pubID op materialDigest ms ≠ binding.digest) :
    readPublicationRosterModel store pubID clientID op materialDigest binding rosterDigest = none := by
  unfold readPublicationRosterModel
  split
  · rfl
  · simp [hAss, roster_material_true, hNe]

/-- A part whose persisted binding differs from `(pubID, clientID, binding.digest, binding.count, idx)`
causes `RosterAssembly.partBinding` to reject assembly. -/
theorem mismatched_part_binding_blocks_assembly (store : RosterStore) (pubID clientID op materialDigest : Nat)
    (binding : RosterBinding) (rosterDigest : RosterDigestFn) {k : Nat} {part : StoredRosterPart}
    (hk : k < binding.count)
    (hStored : store pubID clientID binding.digest k = some part)
    (hBad : part.pubID ≠ pubID ∨ part.clientID ≠ clientID ∨ part.index ≠ k ∨
      part.binding.count ≠ binding.count ∨ part.binding.digest ≠ binding.digest) :
    readPublicationRosterModel store pubID clientID op materialDigest binding rosterDigest = none := by
  have hAux : ∀ idx rem, idx ≤ k → k < idx + rem →
      assemblePartsFrom store pubID clientID binding idx rem = none := by
    intro idx rem
    induction rem generalizing idx with
    | zero => intro hle hlt; omega
    | succ r ih =>
      intro hle hlt
      unfold assemblePartsFrom
      by_cases heq : k = idx
      · subst heq
        rw [hStored]
        have hFalse :
            (decide (part.pubID = pubID ∧ part.clientID = clientID) &&
             rosterCheck "partBinding"
               [decide (part.index = k), decide (part.binding.count = binding.count),
                decide (part.binding.digest = binding.digest)]) = false := by
          rw [roster_partBinding_true]
          rcases hBad with h | h | h | h | h <;> simp [h]
        simp only [hFalse, Bool.false_eq_true, ↓reduceIte]
      · cases hs : store pubID clientID binding.digest idx with
        | none => rfl
        | some _ =>
          simp only
          split
          · have hrec := ih (idx + 1) (by omega) (by omega)
            simp [hrec]
          · rfl
  unfold readPublicationRosterModel
  have hne : binding.count ≠ 0 := by omega
  simp [hne, hAux 0 binding.count (Nat.zero_le k) (by omega)]

/-- Complete stored pages matching `binding` assemble cleanly into `(pages.drop idx).flatten`. -/
theorem assemblePartsFrom_stored (store : RosterStore) (pubID clientID : Nat)
    (binding : RosterBinding) (pages : List (List VersionedMember))
    (hStored : ∀ j (hj : j < pages.length),
      store pubID clientID binding.digest j = some ⟨pubID, clientID, binding, j, pages[j]⟩) :
    ∀ idx rem, idx + rem = pages.length →
      assemblePartsFrom store pubID clientID binding idx rem = some (pages.drop idx).flatten := by
  intro idx rem
  induction rem generalizing idx with
  | zero =>
    intro hsum
    have hge : pages.length ≤ idx := by omega
    simp [assemblePartsFrom, List.drop_eq_nil_iff.mpr hge]
  | succ r ih =>
    intro hsum
    have hidx : idx < pages.length := by omega
    unfold assemblePartsFrom
    rw [hStored idx hidx]
    simp only [roster_partBinding_true, and_self, decide_true, Bool.and_self, ↓reduceIte]
    rw [ih (idx + 1) (by omega)]
    rw [List.drop_eq_getElem_cons hidx]
    rfl

end KanderFormal.Proofs.ReviewPublicationProgress
