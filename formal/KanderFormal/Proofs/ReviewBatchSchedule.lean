import KanderFormal.Proofs.ReviewBatchClosure

/-! An unclosed batch can lose every member. The board then follows the batch
record, while its physical closure slot stays empty. Its latest withdrawal
obligations still participate in the completion gate of a surviving member. -/
namespace KanderFormal.Proofs.ReviewBatchSchedule
open ReviewBatchClosure ReviewBatchDispositions
open ReviewReworkProgress (Ledger Pair RecordStatus)

structure Assignment where
  pairs : List Pair
  ledger : Ledger

inductive Slot where
  | closed (receipt : Receipt)
  | unclosed (planned observed : Batch) (assignments : List Assignment)

def Slot.batch : Slot → Batch
  | .closed r => r.batch
  | .unclosed b _ _ => b

def Slot.stored : Slot → Bool
  | .closed _ => true
  | .unclosed .. => false

def Slot.originals : Slot → Option ReviewCycle.Conclusions
  | .closed r => some r.originals
  | .unclosed .. => none

def matchesPlan (b observed : Batch) :=
  PlanEvidence.accepts "closedBinding" [true, observed.id == b.id, observed.plan == b.plan, observed.target == b.target] &&
  PlanEvidence.accepts "batchCopy" [observed.base == b.base, observed.members == b.members,
    observed.requirements == b.requirements, observed.previous == b.previous, observed.language == b.language]

def voided (gone : Nat → Bool) (b : Batch) :=
  PlanEvidence.accepts "voidBatch" [!b.members.isEmpty, b.members.all gone]

def Slot.usable (gone : Nat → Bool) : Slot → Bool
  | .closed r => r.verified
  | .unclosed b observed _ => matchesPlan b observed && voided gone observed

def owes (gone : Nat → Bool) (a : Assignment) (k : Pair) :=
  let record := ReviewReworkProgress.latest a.ledger k
  let status := record.map ReviewReworkProgress.Record.status
  PlanEvidence.accepts "withdrawal" [gone k.task, record.isSome, status == some .confirmed, status == some .unverifiable]

def Slot.clear (gone : Nat → Bool) : Slot → Bool
  | .closed _ => true
  | .unclosed _ _ as => as.all fun a => !a.pairs.any (owes gone a)

theorem owes_iff : owes gone a k = true ↔ gone k.task = true ∧
    ((ReviewReworkProgress.latest a.ledger k).map ReviewReworkProgress.Record.status ∈
      [none, some .confirmed, some .unverifiable]) := by
  cases h : ReviewReworkProgress.latest a.ledger k with
  | none => simp [owes, h, PlanEvidence.withdrawal_still_owed]
  | some r => cases st : r.status <;> simp [owes, h, st, PlanEvidence.withdrawal_still_owed]

private theorem binding (a b c : Bool) : PlanEvidence.accepts "closedBinding" [true,a,b,c] = (a && b && c) := by
  cases a <;> cases b <;> cases c <;> decide

private theorem copyRule (a b c d e : Bool) : PlanEvidence.accepts "batchCopy" [a,b,c,d,e] =
    (a && b && c && d && e) := by cases a <;> cases b <;> cases c <;> cases d <;> cases e <;> decide

private theorem voidRule (a b : Bool) : PlanEvidence.accepts "voidBatch" [a,b] = (a && b) := by
  cases a <;> cases b <;> decide

theorem usable_unclosed : (Slot.unclosed b raw as).usable gone = true ↔
    ((raw.id = b.id ∧ raw.plan = b.plan) ∧ raw.target = b.target) ∧
    ((((raw.base = b.base ∧ raw.members = b.members) ∧ raw.requirements = b.requirements) ∧
      raw.previous = b.previous) ∧ raw.language = b.language) ∧
    raw.members ≠ [] ∧ (∀ id ∈ raw.members, gone id = true) := by
  simp [Slot.usable, matchesPlan, voided, binding, copyRule, voidRule, and_assoc]

/-- The link is checked with the requested predecessor as its lookup key.
A present closure must verify even when every member has since withdrawn. -/
def next (b : Batch) : List Slot → Bool
  | [] => b.previous == ""
  | s :: _ => b.previous != "" && PlanEvidence.accepts "closedBinding"
      [true, s.batch.id == b.previous, s.batch.plan == b.plan, s.batch.target == b.base]

def fresh (b : Batch) (ss : List Slot) := b.id != "" && !(ss.any fun s => s.batch.id == b.id)

def walk (gone : Nat → Bool) (b : Batch) (ss : List Slot) := match ss with
  | [] => next b []
  | s :: rest => fresh b ss && next b ss && s.usable gone && walk gone s.batch rest

inductive History (gone : Nat → Bool) : List Slot → Prop
  | root : History gone []
  | cons (prev : History gone ss) (unique : fresh s.batch ss = true)
      (link : next s.batch ss = true) (valid : s.usable gone = true) : History gone (s :: ss)

theorem read_history (hist : History gone ss) (unique : fresh b ss = true) (link : next b ss = true) :
    walk gone b ss = true := by
  induction hist generalizing b with
  | root => exact link
  | cons prev u l v ih => simp [walk, unique, link, v, ih u l]

theorem unusable_blocks (bad : s ∈ ss) (invalid : s.usable gone = false) : walk gone b ss = false := by
  induction ss generalizing b with
  | nil => contradiction
  | cons x xs ih =>
    rcases List.mem_cons.mp bad with eq | later
    · subst x; simp [walk, invalid]
    · simp [walk, ih later]

theorem assigned_slot_stored {s : Slot} {id : Nat} {gone : Nat → Bool} (valid : s.usable gone = true) (live : gone id = false)
    (listed : id ∈ s.batch.members) : s.stored = true := by
  cases s with
  | closed => rfl
  | unclosed b raw as =>
    obtain ⟨_, same, _, all⟩ := usable_unclosed.mp valid
    have member := same.1.1.1.2
    have := all id (member ▸ listed)
    simp_all

theorem history_usable (h : History gone ss) : ∀ s ∈ ss, s.usable gone = true := by
  induction h with
  | root => simp
  | cons _ _ _ v ih => exact List.forall_mem_cons.mpr ⟨v, ih⟩

def WithdrawalsSettled (gone : Nat → Bool) : Slot → Prop
  | .closed _ => True
  | .unclosed _ _ assignments => ∀ a ∈ assignments, ∀ k ∈ a.pairs, gone k.task = true →
      ∃ r, ReviewReworkProgress.latest a.ledger k = some r ∧ r.status ≠ .confirmed ∧ r.status ≠ .unverifiable

theorem clear_iff (gone : Nat → Bool) (s : Slot) : s.clear gone = true ↔ WithdrawalsSettled gone s := by
  cases s with
  | closed => simp [Slot.clear, WithdrawalsSettled]
  | unclosed b raw assignments =>
    simp only [Slot.clear, WithdrawalsSettled, List.all_eq_true, Bool.not_eq_true', List.any_eq_false]
    constructor
    · intro all a ha k hk g
      have no := all a ha k hk
      cases h : ReviewReworkProgress.latest a.ledger k with
      | none => simp [owes, h, g, PlanEvidence.withdrawal_still_owed] at no
      | some r =>
        refine ⟨r, rfl, ?_⟩
        cases st : r.status <;> simp_all [owes, PlanEvidence.withdrawal_still_owed]
    · intro settled a ha k hk
      intro bad
      obtain ⟨g, pending⟩ := owes_iff.mp bad
      obtain ⟨r, h, hc, hu⟩ := settled a ha k hk g
      simp [h, hc, hu] at pending

inductive Action where
  | close (entry : Entry)
  | skip (planned observed : Batch) (assignments : List Assignment)

def Action.slot : Action → Slot
  | .close e => .closed e.receipt
  | .skip b raw as => .unclosed b raw as

def Action.apply (gone : Nat → Bool) (p : Plan) (rs : List Slot) : Action → Option KanderFormal.State
  | .close e => closeWithPrevious p rs.length (walk gone e.batch rs) e.batch e.view e.request
  | .skip b raw as => if (Slot.unclosed b raw as).usable gone then some p.state else none

def Action.after (a : Action) (p : Plan) (i : Nat) := if a.slot.stored then mark p i else p

inductive Inputs (gone : Nat → Bool) : List Slot → List Action → Prop
  | nil : Inputs gone ss []
  | close (unique : fresh e.batch ss = true) (link : next e.batch ss = true)
      (author : ReviewAdvanceEvidence.nonblank e.author = true) (checks : Validated e.batch e.view)
      (members : ∀ id ∈ e.batch.members, e.view.excluded id = gone id)
      (tail : Inputs gone (.closed e.receipt :: ss) as) : Inputs gone ss (.close e :: as)
  | skip (unique : fresh b ss = true) (link : next b ss = true)
      (valid : (Slot.unclosed b raw ledgers).usable gone = true)
      (tail : Inputs gone (.unclosed b raw ledgers :: ss) as) : Inputs gone ss (.skip b raw ledgers :: as)

inductive Steps (gone : Nat → Bool) : Plan → List Slot → List Action → Plan → Prop
  | stop : Steps gone p ss [] p
  | cons (run : a.apply gone p ss = some (a.after p ss.length).state)
      (tail : Steps gone (a.after p ss.length) (a.slot :: ss) as final) : Steps gone p ss (a :: as) final

def order (ss : List Slot) (as : List Action) := ss.reverse ++ as.map Action.slot

/-- Already scanned slots retain their physical closure bits. Unprocessed
slots have no closure. The last bit is the unused kernel capacity slot. -/
def layout (ss : List Slot) (n : Nat) := ss.reverse.map Slot.stored ++ List.replicate n false ++ [false]

private theorem layout_cons (ss : List Slot) (s : Slot) (n : Nat) :
    layout (s :: ss) n = ss.reverse.map Slot.stored ++ s.stored :: (List.replicate n false ++ [false]) := by
  simp [layout, List.append_assoc]

private theorem advance_layout (p : Plan) (ss : List Slot) (a : Action) (as : List Action)
    (eq : p.closed = layout ss (a :: as).length) :
    (a.after p ss.length).closed = layout (a.slot :: ss) as.length := by
  rw [layout_cons]
  have start : p.closed = ss.reverse.map Slot.stored ++ false :: (List.replicate as.length false ++ [false]) := by
    simpa [layout, List.replicate_succ, List.append_assoc] using eq
  cases a <;> simp [Action.after, Action.slot, Slot.stored, mark, start, List.set_append_right]

theorem complete (hist : History gone ss) (requests : Inputs gone ss as) (p : Plan)
    (count : p.count = ss.length + as.length) (start : p.closed = layout ss as.length) :
    ∃ final, Steps gone p ss as final ∧ final.sealed = p.sealed ∧ final.count = p.count ∧
      final.closed = (order ss as).map Slot.stored ++ [false] ∧ History gone (order ss as).reverse := by
  induction requests generalizing p with
  | nil => exact ⟨p, .stop, rfl, rfl, by simpa [layout, order] using start, by simpa [order] using hist⟩
  | @close ss as e unique link author checks _ tail ih =>
    let a := Action.close e
    have h := advance_layout p ss a as start
    have inside : ss.length < p.count := by simp at count; omega
    have length : p.closed.length = p.count + 1 := by simp [start, layout, count, Nat.add_assoc]
    have wasOpen : p.closed[ss.length]? = some false := by
      simp [start, layout, List.replicate_succ, List.append_assoc]
    have kernel := close_slot p ss.length inside (by omega) wasOpen
    have view := (aggregate_iff e.view.runs).2 ⟨checks.published, checks.lineage, checks.assigned⟩
    have run : a.apply gone p ss = some (a.after p ss.length).state := by
      simpa [a, Action.apply, Action.after, Action.slot, Slot.stored, closeWithPrevious, guard, view, Entry.request,
        ReviewConclusion.close_request, author, checks.conclusions, checks.git, Materials.current,
        ReviewCycle.accepted_iff.mpr checks.current, checks.bound, read_history hist unique link] using kernel
    obtain ⟨f, steps, sealedEq, size, bits, valid⟩ :=
      ih (.cons hist unique link rfl) (a.after p ss.length) (by simp [a, Action.after, Action.slot, Slot.stored, mark] at count ⊢; omega) h
    exact ⟨f, .cons run steps, sealedEq, size, by simpa [order, Action.slot, List.append_assoc] using bits,
      by simpa [order, Action.slot, List.append_assoc] using valid⟩
  | @skip b ss raw ledgers as unique link usable tail ih =>
    let a := Action.skip b raw ledgers
    have run : a.apply gone p ss = some (a.after p ss.length).state := by
      simp [a, Action.apply, Action.after, Action.slot, Slot.stored, usable]
    obtain ⟨f, steps, sealedEq, size, bits, valid⟩ :=
      ih (.cons hist unique link usable) p (by simp at count ⊢; omega) (advance_layout p ss a as start)
    exact ⟨f, .cons run steps, sealedEq, size, by simpa [order, Action.slot, List.append_assoc] using bits,
      by simpa [order, Action.slot, List.append_assoc] using valid⟩

end KanderFormal.Proofs.ReviewBatchSchedule
