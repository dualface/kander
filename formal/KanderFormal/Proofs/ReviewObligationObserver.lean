import KanderFormal.Proofs.ReviewObligationModel

namespace KanderFormal.Proofs.ReviewObligation

structure OBatch where
  id : Nat
  addedCycle : Nat
  has : Bool
  req : Nat → Bool
  closed : Bool
  closedCycle : Nat
  conc : Nat → Bool
  covered : Nat → Bool

inductive DebtKind where
  | drop
  | recovery
  deriving DecidableEq

structure Debt where
  kind : DebtKind
  role : Nat
  since : Nat
  cycle : Nat

structure Obs where
  planned : Bool
  bound : Bool
  done : Bool
  cycle : Nat
  nextId : Nat
  batches : List OBatch
  debts : List Debt
  dropped : Nat → Bool
  npRecord : Bool
  npReleased : Bool
  npRoles : Nat → Bool
  cycSince : Option Nat

def obsInit : Obs where
  planned := false
  bound := false
  done := false
  cycle := 0
  nextId := 0
  batches := []
  debts := []
  dropped := fun _ => false
  npRecord := false
  npReleased := false
  npRoles := fun _ => false
  cycSince := none

def liveReq (o : Obs) (r : Nat) : Bool := o.batches.any fun b => b.req r

def tailReq (o : Obs) (k r : Nat) : Bool := (o.batches.drop k).any fun b => b.req r

def tailMemberReq (o : Obs) (k r : Nat) : Bool := (o.batches.drop k).any fun b => b.has && b.req r

def recDebtRole (o : Obs) (r : Nat) : Bool := o.debts.any fun d => d.kind == .recovery && d.role == r

def resetRoles (o : Obs) (r : Nat) : Bool :=
  (if o.npRecord then o.npRoles r else recDebtRole o r) || liveReq o r || o.dropped r

def debtsFor (nr : Nat) (kind : DebtKind) (since cycle : Nat) (g : Nat → Bool) : List Debt :=
  (List.range nr).filterMap fun r => if g r then some ⟨kind, r, since, cycle⟩ else none

def firstOpenId (o : Obs) : Option Nat := (o.batches.find? fun b => b.has && !b.closed).map OBatch.id

def closeB (cycle : Nat) (cs cv : Nat → Bool) (x : OBatch) : OBatch :=
  { x with closed := true, closedCycle := cycle, conc := cs, covered := cv }

def observe (nr : Nat) (o : Obs) : Ev → Obs
  | .create => { o with planned := true, bound := true }
  | .addBatch m rs =>
    { o with
      batches := o.batches ++ [⟨o.nextId, o.cycle, m, rs, false, 0, fun _ => false, fun _ => false⟩]
      nextId := o.nextId + 1 }
  | .close k cs cv =>
    { o with
      batches := o.batches.modify k (closeB o.cycle cs cv) }
  | .newCycle => { o with cycle := o.cycle + 1, bound := false }
  | .reset =>
    if !o.planned then
      { o with cycle := o.cycle + 1, bound := false, npRecord := true, npReleased := false, npRoles := fun _ => false }
    else if (List.range nr).any (resetRoles o) then
      { o with
        cycle := o.cycle + 1
        bound := false
        debts := o.debts ++ debtsFor nr .recovery o.nextId (o.cycle + 1) (resetRoles o)
        npRecord := false }
    else { o with cycle := o.cycle + 1, bound := false }
  | .rebind =>
    { o with
      bound := true
      cycSince := if o.batches.any (·.has) then some ((firstOpenId o).getD o.nextId) else o.cycSince }
  | .drop k d =>
    { o with
      batches := o.batches.take k
      debts := if !d && !o.done then o.debts ++ debtsFor nr .drop o.nextId o.cycle (tailMemberReq o k) else o.debts
      dropped := fun r => o.dropped r || tailMemberReq o k r
      npRoles := if o.npRecord then fun r => o.npRoles r || tailReq o k r else o.npRoles }
  | .dropTakes _ => o
  | .releaseDrop => { o with debts := o.debts.filter fun d => d.kind != .drop }
  | .releaseRecovery => { o with npReleased := true }
  | .done _ => { o with done := true }

def Paid (o : Obs) (d : Debt) : Prop :=
  ∃ b ∈ o.batches, d.since ≤ b.id ∧ b.has = true ∧ b.req d.role = true ∧ b.closed = true ∧
    d.cycle ≤ b.closedCycle ∧ b.covered d.role = true

def ReviewedNow (o : Obs) (r : Nat) : Prop :=
  ∃ b ∈ o.batches, b.has = true ∧ b.req r = true ∧ b.closed = true ∧ b.closedCycle = o.cycle ∧ b.conc r = true

def NoPlanSettled (nr : Nat) (o : Obs) : Prop :=
  o.npRecord = true →
    let applies := fun r => o.npRoles r || liveReq o r
    ((∀ r, r < nr → applies r = false) → o.npReleased = true) ∧
      ((∃ r, r < nr ∧ applies r = true) → ∀ r, r < nr → applies r = true → ReviewedNow o r)

def Clear (nr : Nat) (o : Obs) : Prop :=
  (∀ d ∈ o.debts, Paid o d) ∧ NoPlanSettled nr o ∧
    (∀ s, o.cycSince = some s → ∃ b ∈ o.batches, b.has = true ∧ s ≤ b.id)

inductive Accepts (nr b : Nat) : List Ev → St → Prop
  | nil : Accepts nr b [] initSt
  | snoc {h : List Ev} {st : St} (e : Ev) : Accepts nr b h st → Guard nr b st e → Accepts nr b (h ++ [e]) (post nr st e)

def obsOf (nr : Nat) (h : List Ev) : Obs := h.foldl (observe nr) obsInit

theorem obsOf_snoc (nr : Nat) (h : List Ev) (e : Ev) : obsOf nr (h ++ [e]) = observe nr (obsOf nr h) e := by
  simp [obsOf, List.foldl_append]

def posOf (l : List OBatch) (s : Nat) : Nat := (l.filter fun b => decide (b.id < s)).length

def Sorted (l : List OBatch) : Prop := ∀ i j (hi : i < l.length) (hj : j < l.length), i < j → l[i].id < l[j].id

theorem posOf_le_length (l : List OBatch) (s : Nat) : posOf l s ≤ l.length := List.length_filter_le _ _

theorem posOf_take_le {l : List OBatch} {s k : Nat} : posOf (l.take k) s ≤ posOf l s :=
  ((List.take_sublist k l).filter _).length_le

theorem posOf_take_le_k {l : List OBatch} {s k : Nat} : posOf (l.take k) s ≤ k :=
  Nat.le_trans (posOf_le_length _ _) (List.length_take_le k l)

theorem posOf_all {l : List OBatch} {s : Nat} (h : ∀ b ∈ l, b.id < s) : posOf l s = l.length := by
  simp only [posOf]
  rw [List.filter_eq_self.mpr (fun b hb => by simpa using h b hb)]

theorem lt_posOf {l : List OBatch} {s i : Nat} (hs : Sorted l) (hi : i < l.length) (h : l[i].id < s) :
    i < posOf l s := by
  have hall : ∀ b ∈ l.take (i + 1), b.id < s := by
    intro b hb
    obtain ⟨j, hj, rfl⟩ := List.getElem_of_mem hb
    simp only [List.length_take] at hj
    simp only [List.getElem_take]
    rcases Nat.lt_or_ge j i with hlt | hge
    · exact Nat.lt_trans (hs j i (by omega) hi hlt) h
    · have : j = i := by omega
      subst this; exact h
  have h1 := posOf_all hall
  have h2 : posOf (l.take (i + 1)) s ≤ posOf l s := posOf_take_le
  simp only [List.length_take] at h1
  omega

theorem le_id_of_posOf {l : List OBatch} {s i : Nat} (hs : Sorted l) (hi : i < l.length) (h : posOf l s ≤ i) :
    s ≤ l[i].id := by
  rcases Nat.lt_or_ge l[i].id s with hlt | hge
  · exact absurd (lt_posOf hs hi hlt) (by omega)
  · exact hge

theorem posOf_append_of_le {l : List OBatch} {b : OBatch} {s : Nat} (h : s ≤ b.id) :
    posOf (l ++ [b]) s = posOf l s := by
  simp [posOf, List.filter_append, show ¬ b.id < s by omega]

theorem posOf_le_of {l : List OBatch} {s k : Nat} (hk : k ≤ l.length)
    (h : ∀ i (hi : i < l.length), k ≤ i → s ≤ l[i].id) : posOf l s ≤ k := by
  have hd : (l.drop k).filter (fun b => decide (b.id < s)) = [] := by
    rw [List.filter_eq_nil_iff]
    intro b hb
    obtain ⟨j, hj, rfl⟩ := List.getElem_of_mem hb
    simp only [List.length_drop] at hj
    simp only [List.getElem_drop, decide_eq_true_eq, Nat.not_lt]
    exact h (k + j) (by omega) (by omega)
  have : posOf l s = posOf (l.take k) s := by
    simp only [posOf]
    conv => lhs; rw [← List.take_append_drop k l]
    rw [List.filter_append, hd, List.append_nil]
  rw [this]
  exact posOf_take_le_k

theorem posOf_at {l : List OBatch} {k : Nat} (hs : Sorted l) (hk : k < l.length) : posOf l l[k].id ≤ k :=
  posOf_le_of (Nat.le_of_lt hk) fun i hi hki => by
    rcases Nat.eq_or_lt_of_le hki with rfl | hlt
    · exact Nat.le_refl _
    · exact Nat.le_of_lt (hs k i hk hi hlt)

end KanderFormal.Proofs.ReviewObligation
