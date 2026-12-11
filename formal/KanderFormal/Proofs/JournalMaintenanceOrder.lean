import KanderFormal.Proofs.JournalPartition

/-! Production `(ModTime, file.name)` ordering, sorted committed history,
partition window refusal, and single-entry `pruneCommitted` protection lemmas
used by `Proofs.JournalMaintenanceRecovery`. -/
namespace KanderFormal.Proofs.JournalMaintenanceOrder

open KanderFormal
open KanderFormal.Proofs.JournalPartition

private abbrev p0 : Params := fun _ => 0

/-- One record in `.kander/operations/`, preserving its on-disk `modTime` and
file ID alongside its `JournalPartition.JP` projection. -/
structure JournalEntry where
  id      : String
  modTime : Nat
  jp      : JP
  deriving DecidableEq

/-- Lexicographical comparison over `List Nat` (used for UTF-8 codepoint order
of `id ++ ".json"` matching Go's `file.name > other.file.name`). -/
def lexLt : List Nat → List Nat → Bool
  | [], [] => false
  | [], _ :: _ => true
  | _ :: _, [] => false
  | a :: as, b :: bs => if a == b then lexLt as bs else decide (a < b)

theorem lexLt_asymm : ∀ xs ys, lexLt xs ys = true → lexLt ys xs = false
  | [], [] => by simp [lexLt]
  | [], _ :: _ => by simp [lexLt]
  | _ :: _, [] => by simp [lexLt]
  | a :: as, b :: bs => by
    unfold lexLt
    by_cases h : a = b
    · subst h; simp only [beq_self_eq_true, ↓reduceIte]; exact lexLt_asymm as bs
    · have hne : (a == b) = false := beq_false_of_ne h
      have hne' : (b == a) = false := beq_false_of_ne (Ne.symm h)
      simp only [hne, hne', Bool.false_eq_true, ↓reduceIte, decide_eq_true_eq, decide_eq_false_iff_not]
      omega

theorem lexLt_trans : ∀ xs ys zs,
    lexLt xs ys = true → lexLt ys zs = true → lexLt xs zs = true
  | [], [], _ => by simp [lexLt]
  | [], _ :: _, [] => by simp [lexLt]
  | [], _ :: _, _ :: _ => by simp [lexLt]
  | _ :: _, [], _ => by simp [lexLt]
  | _ :: _, _ :: _, [] => by simp [lexLt]
  | a :: as, b :: bs, c :: cs => by
    unfold lexLt
    by_cases hab : a = b
    · subst hab
      by_cases hbc : a = c
      · subst hbc; simp only [beq_self_eq_true, ↓reduceIte]; exact lexLt_trans as bs cs
      · have hne : (a == c) = false := beq_false_of_ne hbc
        simp only [beq_self_eq_true, hne, Bool.false_eq_true, ↓reduceIte]
        intro _ h2; exact h2
    · by_cases hbc : b = c
      · subst hbc
        have hne : (a == b) = false := beq_false_of_ne hab
        simp only [hne, beq_self_eq_true, Bool.false_eq_true, ↓reduceIte]
        intro h1 _; exact h1
      · have hne1 : (a == b) = false := beq_false_of_ne hab
        have hne2 : (b == c) = false := beq_false_of_ne hbc
        simp only [hne1, hne2, Bool.false_eq_true, ↓reduceIte, decide_eq_true_eq]
        intro h1 h2
        have hac : a ≠ c := by omega
        have hne3 : (a == c) = false := beq_false_of_ne hac
        simp only [hne3, Bool.false_eq_true, ↓reduceIte, decide_eq_true_eq]
        omega

theorem lexLt_total_false : ∀ xs ys,
    lexLt xs ys = false → lexLt ys xs = false → xs = ys
  | [], [] => fun _ _ => rfl
  | [], _ :: _ => by simp [lexLt]
  | _ :: _, [] => by simp [lexLt]
  | a :: as, b :: bs => by
    unfold lexLt
    by_cases h : a = b
    · subst h
      simp only [beq_self_eq_true, ↓reduceIte]
      intro h1 h2
      exact congrArg (a :: ·) (lexLt_total_false as bs h1 h2)
    · have hne : (a == b) = false := beq_false_of_ne h
      have hne' : (b == a) = false := beq_false_of_ne (Ne.symm h)
      simp only [hne, hne', Bool.false_eq_true, ↓reduceIte, decide_eq_false_iff_not]
      omega

def nameKey (id : String) : List Nat :=
  (id ++ ".json").toList.map Char.toNat

/-- Production descending `(ModTime, file.name)` comparator matching
`internal/board/journal_retention.go:84-89`: newer `ModTime` ranks first
(smaller index); ties break by larger `file.name` (`id ++ ".json"`). -/
def entryHigherRank (a b : JournalEntry) : Bool :=
  if a.modTime == b.modTime then lexLt (nameKey b.id) (nameKey a.id)
  else decide (b.modTime < a.modTime)

theorem entryHigherRank_asymm (a b : JournalEntry)
    (h : entryHigherRank a b = true) : entryHigherRank b a = false := by
  unfold entryHigherRank at h ⊢
  by_cases hm : a.modTime = b.modTime
  · simp [hm] at h ⊢; exact lexLt_asymm _ _ h
  · have hm' : b.modTime ≠ a.modTime := Ne.symm hm
    simp [hm, hm'] at h ⊢; omega

theorem entryHigherRank_not_trans (a b c : JournalEntry)
    (h1 : entryHigherRank b a = false) (h2 : entryHigherRank c b = false) :
    entryHigherRank c a = false := by
  unfold entryHigherRank at h1 h2 ⊢
  by_cases hba : b.modTime = a.modTime <;> by_cases hcb : c.modTime = b.modTime
  · simp [hba, hcb] at h1 h2 ⊢
    cases h : lexLt (nameKey a.id) (nameKey c.id) with
    | false => rfl
    | true =>
      cases hab : lexLt (nameKey b.id) (nameKey a.id) with
      | true =>
        have := lexLt_trans _ _ _ hab h
        rw [this] at h2; cases h2
      | false =>
        have heq := lexLt_total_false _ _ h1 hab
        rw [heq] at h
        rw [h] at h2; cases h2
  · have hlt : c.modTime < b.modTime := by simp [hcb] at h2; omega
    have hca : c.modTime ≠ a.modTime := by omega
    simp [hca]; omega
  · have hlt : b.modTime < a.modTime := by simp [hba] at h1; omega
    have hca : c.modTime ≠ a.modTime := by omega
    simp [hca]; omega
  · simp [hba] at h1; simp [hcb] at h2
    have hca : c.modTime ≠ a.modTime := by omega
    simp [hca]; omega

/-- Committed history sorted descending by production `(ModTime, file.name)`
order (`internal/board/journal_retention.go:84-89`). -/
def SortedByModTime (xs : List JournalEntry) : Prop :=
  xs.Pairwise (fun x y => entryHigherRank y x = false)

/-- Insert one entry into a `SortedByModTime` list at its true `(ModTime, file.name)`
position (matching `os.Rename` preserving `ModTime` followed by `sort.Slice`). -/
def insertByModTime (e : JournalEntry) : List JournalEntry → List JournalEntry
  | [] => [e]
  | x :: xs =>
    if entryHigherRank e x then e :: x :: xs
    else x :: insertByModTime e xs

theorem mem_insertByModTime (e x : JournalEntry) (xs : List JournalEntry) :
    x ∈ insertByModTime e xs ↔ x = e ∨ x ∈ xs := by
  induction xs with
  | nil => simp [insertByModTime]
  | cons y ys ih =>
    unfold insertByModTime
    split
    · simp
    · simp [ih, or_left_comm]

theorem insertByModTime_sorted (e : JournalEntry) (xs : List JournalEntry)
    (hs : SortedByModTime xs) : SortedByModTime (insertByModTime e xs) := by
  induction xs with
  | nil => simp [insertByModTime, SortedByModTime]
  | cons y ys ih =>
    unfold insertByModTime
    cases hcmp : entryHigherRank e y with
    | true =>
      simp only [↓reduceIte, SortedByModTime, List.pairwise_cons] at hs ⊢
      refine ⟨?_, hs.1, hs.2⟩
      intro z hz
      simp only [List.mem_cons] at hz
      rcases hz with heq | hmem
      · rw [heq]; exact entryHigherRank_asymm e y hcmp
      · exact entryHigherRank_not_trans e y z (entryHigherRank_asymm e y hcmp) (hs.1 z hmem)
    | false =>
      simp only [Bool.false_eq_true, ↓reduceIte, SortedByModTime, List.pairwise_cons] at hs ⊢
      refine ⟨?_, ih hs.2⟩
      intro z hz
      rw [mem_insertByModTime] at hz
      rcases hz with rfl | hmem
      · exact hcmp
      · exact hs.1 z hmem

theorem eraseIdx_sorted (xs : List JournalEntry) (idx : Nat)
    (hs : SortedByModTime xs) : SortedByModTime (xs.eraseIdx idx) :=
  List.Pairwise.sublist (List.eraseIdx_sublist xs idx) hs

theorem mem_eraseIdx_of_ne (xs : List JournalEntry) (idx : Nat) (hidx : idx < xs.length)
    {e : JournalEntry} (hmem : e ∈ xs) (hne : e ≠ xs[idx]'hidx) :
    e ∈ xs.eraseIdx idx := by
  induction xs generalizing idx with
  | nil => cases hidx
  | cons hd tl ih =>
    cases idx with
    | zero =>
      simp only [List.eraseIdx_zero, List.tail_cons]
      simp only [List.mem_cons] at hmem
      rcases hmem with rfl | htl
      · exact absurd rfl hne
      · exact htl
    | succ k =>
      simp only [List.eraseIdx_cons_succ, List.mem_cons]
      simp only [List.mem_cons] at hmem
      rcases hmem with rfl | htl
      · exact Or.inl rfl
      · exact Or.inr (ih k (Nat.lt_of_succ_lt_succ hidx) htl hne)

/-- Number of entries in `xs` matching operation ID `opID`. -/
def countID (opID : String) : List JournalEntry → Nat
  | [] => 0
  | e :: rest => (if e.id == opID then 1 else 0) + countID opID rest

theorem countID_eq_zero_iff (opID : String) (xs : List JournalEntry) :
    countID opID xs = 0 ↔ ∀ e ∈ xs, e.id ≠ opID := by
  induction xs with
  | nil => simp [countID]
  | cons hd tl ih =>
    simp only [countID, List.mem_cons, forall_eq_or_imp]
    by_cases h : hd.id = opID
    · simp [h]
    · have hne : (hd.id == opID) = false := beq_false_of_ne h
      simp [hne, h, ih]

theorem countID_insertByModTime (opID : String) (e : JournalEntry) (xs : List JournalEntry) :
    countID opID (insertByModTime e xs) = (if e.id == opID then 1 else 0) + countID opID xs := by
  induction xs with
  | nil => simp [insertByModTime, countID]
  | cons hd tl ih =>
    unfold insertByModTime
    split
    · simp [countID]
    · simp only [countID, ih]; omega

theorem countID_eraseIdx (opID : String) (xs : List JournalEntry) (idx : Nat) (hidx : idx < xs.length) :
    countID opID (xs.eraseIdx idx) + (if (xs[idx]'hidx).id == opID then 1 else 0) = countID opID xs := by
  induction xs generalizing idx with
  | nil => cases hidx
  | cons hd tl ih =>
    cases idx with
    | zero =>
      simp only [List.eraseIdx_zero, List.tail_cons, List.getElem_cons_zero, countID]
      omega
    | succ k =>
      simp only [List.eraseIdx_cons_succ, List.getElem_cons_succ, countID]
      have h := ih k (Nat.lt_of_succ_lt_succ hidx)
      omega

/-- Physical-slot-to-disk-history correspondence once `activeRec` entered `committed/`:
either the record is still on disk in `committed/` (`slot = 5` and present in `history`),
or `pruneCommitted` deleted it (`slot = 6` and absent from `history`). -/
def ActiveSlotMatchesHistory (opID : String) (activeModTime : Nat) (staged : Bool)
    (activeRec : JP) (history : List JournalEntry) : Prop :=
  (activeRec = ⟨5, staged, true⟩ ∧ ⟨opID, activeModTime, ⟨5, staged, true⟩⟩ ∈ history) ∨
  (activeRec = ⟨6, staged, true⟩ ∧ ⟨opID, activeModTime, ⟨5, staged, true⟩⟩ ∉ history)

/-! ## Multi-record journal partitioning and maintenance window -/

def JournalEntry.partitionStep (e : JournalEntry) : JournalEntry :=
  match step Machines.JournalPartition.journalPartitionMachine p0 (enc e.jp) ⟨"partitionMove", []⟩ with
  | some _ =>
    if e.jp.slot = 1 then { e with jp := { e.jp with slot := 3, pub := false } }
    else if e.jp.slot = 2 ∨ e.jp.slot = 4 then { e with jp := { e.jp with slot := 5, pub := true } }
    else e
  | none => e

def partitionAll (maintenance activeCards : Bool) (entries : List JournalEntry) :
    Option (List JournalEntry) :=
  let allowed := entries.all fun e =>
    (step Machines.JournalPartition.journalPartitionMachine p0 (enc e.jp)
      ⟨"partitionWindowAllowed", [boolV maintenance, boolV activeCards]⟩).isSome
  if !allowed then none
  else some (entries.map JournalEntry.partitionStep)

theorem legacy_partition_refused_without_maintenance (entries : List JournalEntry)
    (hvalid : ∀ e ∈ entries, e.jp.slot < 7)
    (hleg : ∃ e ∈ entries, e.jp.slot = 1 ∨ e.jp.slot = 2) :
    partitionAll false true entries = none := by
  obtain ⟨e, hmem, hsl⟩ := hleg
  have hnone : step Machines.JournalPartition.journalPartitionMachine p0 (enc e.jp)
      ⟨"partitionWindowAllowed", [boolV false, boolV true]⟩ = none :=
    (partitionWindow_spec p0 e.jp (hvalid e hmem)).1 hsl
  have hfalse : (entries.all fun x =>
      (step Machines.JournalPartition.journalPartitionMachine p0 (enc x.jp)
        ⟨"partitionWindowAllowed", [boolV false, boolV true]⟩).isSome) = false := by
    cases hall : entries.all (fun x =>
        (step Machines.JournalPartition.journalPartitionMachine p0 (enc x.jp)
          ⟨"partitionWindowAllowed", [boolV false, boolV true]⟩).isSome) with
    | false => rfl
    | true =>
      rw [List.all_eq_true] at hall
      have := hall e hmem
      rw [hnone] at this
      cases this
  simp [partitionAll, hfalse]

theorem unpartitioned_only_partitions_without_maintenance (entries : List JournalEntry)
    (hvalid : ∀ e ∈ entries, e.jp.slot < 7)
    (hnoleg : ∀ e ∈ entries, e.jp.slot ≠ 1 ∧ e.jp.slot ≠ 2) :
    ∃ out, partitionAll false true entries = some out ∧
      ∀ e ∈ out, e.jp.slot ≠ 1 ∧ e.jp.slot ≠ 2 ∧ e.jp.slot ≠ 4 := by
  have hall : (entries.all fun x =>
      (step Machines.JournalPartition.journalPartitionMachine p0 (enc x.jp)
        ⟨"partitionWindowAllowed", [boolV false, boolV true]⟩).isSome) = true := by
    rw [List.all_eq_true]
    intro x hx
    rw [step_partitionWindowAllowed p0 x.jp (hvalid x hx)]
    obtain ⟨hn1, hn2⟩ := hnoleg x hx
    simp [hn1, hn2]
  refine ⟨entries.map JournalEntry.partitionStep, by simp [partitionAll, hall], ?_⟩
  intro y hy
  obtain ⟨e, hmem, rfl⟩ := List.mem_map.mp hy
  obtain ⟨hn1, hn2⟩ := hnoleg e hmem
  have hsl := hvalid e hmem
  unfold JournalEntry.partitionStep
  rw [step_partitionMove p0 e.jp hsl]
  have : e.jp.slot = 0 ∨ e.jp.slot = 3 ∨ e.jp.slot = 4 ∨ e.jp.slot = 5 ∨ e.jp.slot = 6 := by omega
  rcases this with h | h | h | h | h <;> simp [h]

/-! ## Multi-record `pruneCommitted` retention and per-entry protection -/

def pruneStepOne (stagingValid withinRetention : Bool) (e : JournalEntry) : JournalEntry :=
  match step Machines.JournalPartition.journalPartitionMachine p0 (enc e.jp)
      ⟨"prune", [boolV stagingValid, boolV withinRetention]⟩ with
  | some _ => { e with jp := { e.jp with slot := 6 } }
  | none => e

def pruneSortedCommitted (stagingValid : Bool) (retention : Nat)
    (committed : List JournalEntry) : Option (List JournalEntry) :=
  if !stagingValid then none
  else
    some ((committed.zipIdx).map fun (e, idx) =>
      pruneStepOne true (decide (idx < retention)) e)

def HistoryPrunedCorrectly (retention : Nat) (before after : List JournalEntry) : Prop :=
  after.length = before.length ∧
  ∀ (i : Nat) (hi : i < before.length) (hi' : i < after.length),
    let e := before[i]
    let e' := after[i]
    (i < retention → e' = e) ∧
    (e.jp.staged = true → e' = e) ∧
    (e.jp.slot ≠ 5 → e' = e) ∧
    (i ≥ retention → e.jp.slot = 5 → e.jp.staged = false → e'.jp.slot = 6)

theorem prune_committed_retention_and_pinning (retention : Nat) (committed : List JournalEntry)
    (hvalid : ∀ e ∈ committed, e.jp.slot < 7) :
    pruneSortedCommitted false retention committed = none ∧
    (∃ out, pruneSortedCommitted true retention committed = some out ∧
      HistoryPrunedCorrectly retention committed out) := by
  refine ⟨rfl, ?_⟩
  refine ⟨(committed.zipIdx).map (fun p => pruneStepOne true (decide (p.2 < retention)) p.1),
    rfl, by simp, ?_⟩
  intro i hi hi'
  simp only [List.getElem_map, List.getElem_zipIdx, Nat.zero_add]
  have hsl : committed[i].jp.slot < 7 := hvalid committed[i] (List.getElem_mem hi)
  refine ⟨?_, ?_, ?_, ?_⟩
  · intro hlt
    have hwin : decide (i < retention) = true := decide_eq_true hlt
    simp only [pruneStepOne, hwin]
    rw [prune_protected_refused p0 committed[i].jp hsl true true (Or.inr (Or.inl rfl))]
  · intro hstg
    simp only [pruneStepOne]
    rw [prune_protected_refused p0 committed[i].jp hsl true _ (Or.inr (Or.inr (Or.inr hstg)))]
  · intro hne5
    simp only [pruneStepOne]
    rw [prune_protected_refused p0 committed[i].jp hsl true _ (Or.inr (Or.inr (Or.inl hne5)))]
  · intro hge h5 hnstg
    have hwin : decide (i < retention) = false := decide_eq_false (by omega)
    simp only [pruneStepOne, hwin]
    rw [step_prune p0 committed[i].jp hsl true false]
    simp [h5, hnstg]

/-- Fixed-point condition for live `committed/` disk history after pruning. -/
def HistoryFullyPruned (retention : Nat) (hist : List JournalEntry) : Prop :=
  ∀ (i : Nat) (hi : i < hist.length),
    step Machines.JournalPartition.journalPartitionMachine p0 (enc (hist[i]'hi).jp)
      ⟨"prune", [boolV true, boolV (decide (i < retention))]⟩ = none

/-- Protection invariant linking a live disk history `cur` back to a pre-prune
sorted history `base`: `cur` stays sorted by `(ModTime, file.name)`, every entry
comes from `base`, top `retention` entries keep their exact ranks, and every
migration-pinned or non-committed entry remains on disk. -/
def HistoryProtectedFrom (retention : Nat) (base cur : List JournalEntry) : Prop :=
  SortedByModTime cur ∧
  (∀ e ∈ cur, e ∈ base) ∧
  (∀ i < retention, cur[i]? = base[i]?) ∧
  (∀ e ∈ base, e.jp.staged = true → e ∈ cur) ∧
  (∀ e ∈ base, e.jp.slot ≠ 5 → e ∈ cur)

theorem prune_accept_facts {e : JournalEntry} (hsl : e.jp.slot < 7)
    {stagingValid : Bool} {idx retention : Nat}
    (hstep : step Machines.JournalPartition.journalPartitionMachine p0 (enc e.jp)
      ⟨"prune", [boolV stagingValid, boolV (decide (idx < retention))]⟩ =
      some (enc { e.jp with slot := 6 })) :
    stagingValid = true ∧ idx ≥ retention ∧ e.jp.slot = 5 ∧ e.jp.staged = false := by
  rw [step_prune p0 e.jp hsl] at hstep
  by_cases hs : stagingValid = true
  · subst hs
    by_cases hw : idx < retention
    · simp [hw] at hstep
    · by_cases h5 : e.jp.slot = 5
      · by_cases hst : e.jp.staged = false
        · exact ⟨rfl, by omega, h5, hst⟩
        · simp [hw, h5, hst] at hstep
      · simp [hw, h5] at hstep
  · simp [hs] at hstep

theorem pruneOne_preserves_protected {base cur : List JournalEntry}
    {retention idx : Nat} (hidx : idx < cur.length)
    (hvalid : ∀ e ∈ cur, e.jp.slot < 7)
    (hprot : HistoryProtectedFrom retention base cur)
    (hstep : step Machines.JournalPartition.journalPartitionMachine p0 (enc (cur[idx]'hidx).jp)
      ⟨"prune", [boolV true, boolV (decide (idx < retention))]⟩ =
      some (enc { (cur[idx]'hidx).jp with slot := 6 })) :
    HistoryProtectedFrom retention base (cur.eraseIdx idx) := by
  rcases hprot with ⟨hsort, hsub, htop, hpin, hnon5⟩
  obtain ⟨_, hge, h5, hnstg⟩ := prune_accept_facts (hvalid _ (List.getElem_mem hidx)) hstep
  refine ⟨eraseIdx_sorted cur idx hsort, ?_, ?_, ?_, ?_⟩
  · intro e he
    exact hsub e (List.Sublist.subset (List.eraseIdx_sublist cur idx) he)
  · intro i hi
    rw [List.getElem?_eraseIdx_of_lt (by omega)]
    exact htop i hi
  · intro e he hstg
    have hmem := hpin e he hstg
    refine mem_eraseIdx_of_ne cur idx hidx hmem ?_
    intro heq; rw [heq] at hstg; rw [hstg] at hnstg; cases hnstg
  · intro e he hne5
    have hmem := hnon5 e he hne5
    refine mem_eraseIdx_of_ne cur idx hidx hmem ?_
    intro heq; rw [heq] at hne5; exact hne5 h5

def findPrunableIdxAux (retention : Nat) : Nat → List JournalEntry → Option Nat
  | _, [] => none
  | k, e :: rest =>
    if decide (k ≥ retention) && (e.jp.slot == 5) && !e.jp.staged then some k
    else findPrunableIdxAux retention (k + 1) rest

def findPrunableIdx (retention : Nat) (hist : List JournalEntry) : Option Nat :=
  findPrunableIdxAux retention 0 hist

private theorem findPrunableIdxAux_some (retention : Nat) :
    ∀ (k : Nat) (hist : List JournalEntry) {idx : Nat},
      findPrunableIdxAux retention k hist = some idx →
      ∃ (_ : idx ≥ k) (hidx : idx - k < hist.length),
        idx ≥ retention ∧ (hist[idx - k]'hidx).jp.slot = 5 ∧ (hist[idx - k]'hidx).jp.staged = false
  | _, [], _, h => by simp [findPrunableIdxAux] at h
  | k, e :: rest, idx, h => by
    unfold findPrunableIdxAux at h
    by_cases hc : decide (k ≥ retention) && (e.jp.slot == 5) && !e.jp.staged
    · simp only [hc, ↓reduceIte, Option.some.injEq] at h
      subst h
      simp only [Bool.and_eq_true, decide_eq_true_eq, beq_iff_eq, Bool.not_eq_true'] at hc
      exact ⟨Nat.le_refl k, by simp, hc.1.1, by simpa [Nat.sub_self] using hc.1.2, by simpa [Nat.sub_self] using hc.2⟩
    · simp only [hc, Bool.false_eq_true, ↓reduceIte] at h
      obtain ⟨hge, hidx, hret, h5, hnstg⟩ := findPrunableIdxAux_some retention (k + 1) rest h
      have hsub : idx - k = (idx - (k + 1)) + 1 := by omega
      refine ⟨by omega, by simp; omega, hret, ?_, ?_⟩
      · have : (e :: rest)[idx - k]'(by simp; omega) = rest[idx - (k + 1)]'hidx := by
          simp [hsub]
        rw [this]; exact h5
      · have : (e :: rest)[idx - k]'(by simp; omega) = rest[idx - (k + 1)]'hidx := by
          simp [hsub]
        rw [this]; exact hnstg

theorem findPrunableIdx_some {retention : Nat} {hist : List JournalEntry} {idx : Nat}
    (h : findPrunableIdx retention hist = some idx) :
    ∃ (hidx : idx < hist.length),
      idx ≥ retention ∧ (hist[idx]'hidx).jp.slot = 5 ∧ (hist[idx]'hidx).jp.staged = false := by
  obtain ⟨_, hidx, hret, h5, hnstg⟩ := findPrunableIdxAux_some retention 0 hist h
  exact ⟨by simpa using hidx, hret, by simpa using h5, by simpa using hnstg⟩

private theorem findPrunableIdxAux_none (retention : Nat) :
    ∀ (k : Nat) (hist : List JournalEntry),
      findPrunableIdxAux retention k hist = none →
      ∀ (j : Nat) (hj : j < hist.length),
        ¬ (k + j ≥ retention ∧ (hist[j]'hj).jp.slot = 5 ∧ (hist[j]'hj).jp.staged = false)
  | _, [], _, _, hj => by cases hj
  | k, e :: rest, h, j, hj => by
    unfold findPrunableIdxAux at h
    by_cases hc : decide (k ≥ retention) && (e.jp.slot == 5) && !e.jp.staged
    · simp [hc] at h
    · simp only [hc, Bool.false_eq_true, ↓reduceIte] at h
      cases j with
      | zero =>
        intro ⟨h1, h2, h3⟩
        simp only [Nat.add_zero, List.getElem_cons_zero] at h1 h2 h3
        apply hc
        simp [h1, h2, h3]
      | succ m =>
        intro ⟨h1, h2, h3⟩
        exact findPrunableIdxAux_none retention (k + 1) rest h m (Nat.lt_of_succ_lt_succ hj)
          ⟨by omega, h2, h3⟩

theorem findPrunableIdx_none {retention : Nat} {hist : List JournalEntry}
    (hvalid : ∀ e ∈ hist, e.jp.slot < 7)
    (h : findPrunableIdx retention hist = none) :
    HistoryFullyPruned retention hist := by
  intro i hi
  have hno := findPrunableIdxAux_none retention 0 hist h i hi
  simp only [Nat.zero_add] at hno
  rw [step_prune p0 (hist[i]'hi).jp (hvalid _ (List.getElem_mem hi))]
  by_cases h1 : i < retention
  · simp [h1]
  · by_cases h2 : (hist[i]'hi).jp.slot = 5
    · by_cases h3 : (hist[i]'hi).jp.staged = false
      · exact absurd ⟨by omega, h2, h3⟩ hno
      · simp [h1, h2, h3]
    · simp [h1, h2]

end KanderFormal.Proofs.JournalMaintenanceOrder
