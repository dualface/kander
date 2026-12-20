import KanderFormal.Proofs.ReviewSpecDocument
import KanderFormal.Proofs.UnifiedWorkflowControl

namespace KanderFormal.Proofs.TaskBoard

open KanderFormal Machines WorkflowRecords
abbrev Goal := WorkflowProgress.Goal

structure Bounds where
  maxClaimGen : Nat
  deriving DecidableEq, Repr

def Bounds.claimParams (b : Bounds) : Params := fun _ => b.maxClaimGen
def Bounds.deliveryParams (b : Bounds) : Params := fun k => if k == "maxGen" then b.maxClaimGen else 18446744073709551615
def Bounds.cardParams : Params := fun _ => 1

structure TaskGit where
  branch : String := ""
  target : String := ""
  deriving DecidableEq

def validTargetSegment (s : List Char) : Bool :=
  let ascii := fun c : Char => c.isAlpha || c.isDigit
  s.head?.any ascii && s.all (fun c => ascii c || ['.', '_', '-'].contains c) &&
    !(".lock".toList.isSuffixOf s) && s.getLast? != some '.' && !(s.zip s.tail).contains ('.', '.')

def validTarget (s : String) : Bool :=
  let chars := s.toList
  s.isEmpty || (chars.length ≤ 100 && s != "HEAD" &&
    !("refs/".toList.isPrefixOf chars) && !("group/".toList.isPrefixOf chars) &&
    (chars.splitOn '/').all validTargetSegment)

def TaskGit.valid (spec : TaskGit) : Bool := !spec.branch.isEmpty && validTarget spec.target

def validOID (s : String) : Bool :=
  s.length == 40 && s.toList.all fun ch => ch.isDigit || ('a' ≤ ch && ch ≤ 'f')

structure MemberSlot where
  taskID : Nat
  goal : Goal
  card : CardLifecycle.Card
  claim : ServerClaim.Cl
  delivery : ServerDelivery.Dl
  cardRev : Nat
  cycleBound : Bool
  receiptGen : Option Nat
  receiptMemberGen : Option Nat
  archivedRecord : Option ArchiveRecord
  doneResult : Option Result
  git : TaskGit := {}
  storedSpec : Option StoredSpec := none
  crlf : Bool := false
  handoffTo : Option Nat := none
  contractDigest : Nat := 0

def MemberSlot.specDigest (m : MemberSlot) := m.storedSpec.map StoredSpec.digest
def MemberSlot.claimedState (m : MemberSlot) : Bool := m.card.col == 2 || m.card.col == 3

structure SpecEdit where
  key : Nat
  scope : Nat
  proofs : Nat := 0
  taskID : Nat
  expected : Nat
  generation : Nat
  tokenGen : Nat
  holderTask : Nat
  git : TaskGit
  digest : Nat
  received : Nat
  body : Option BoardText := none
  path : String := "spec.md"
  decision : String := ""
  contractDigest : Option Nat := none
  ticksOnly : Bool := false
  deriving DecidableEq

def SpecEdit.approved (q : SpecEdit) := ReviewAdvanceEvidence.nonblank q.decision
def SpecEdit.scopedKey (q : SpecEdit) : ScopedKey := (q.key, q.scope, q.holderTask, q.tokenGen, q.proofs, q.taskID, q.path)
def SpecEdit.targetContractDigest (q : SpecEdit) (m : MemberSlot) : Nat := q.contractDigest.getD m.contractDigest
def SpecEdit.contractChanged (q : SpecEdit) (m : MemberSlot) : Bool :=
  (q.git.target != m.git.target) || (q.targetContractDigest m != m.contractDigest)
def SpecEdit.change (q : SpecEdit) (m : MemberSlot) : Nat :=
  if q.contractChanged m then 2 else if q.ticksOnly then 1 else 0
def SpecEdit.baseDigest (q : SpecEdit) (m : MemberSlot) := (q.body.map (·.normalized m.crlf)).getD q.received

def SpecEdit.snapshot (q : SpecEdit) (m : MemberSlot) : StoredSpec :=
  ⟨q.baseDigest m, if CardLifecycle.records m.card (q.change m) q.approved then
    some ⟨m.cardRev + 1, q.decision, m.git.target, q.git.target⟩ else none⟩

def SpecEdit.committedDigest (q : SpecEdit) (m : MemberSlot) := (q.snapshot m).digest

def SpecEdit.apply (q : SpecEdit) (m : MemberSlot) : MemberSlot :=
  { m with
    card := { m.card with dec := if (q.snapshot m).appended.isSome then m.card.dec + 1 else m.card.dec },
    git := q.git, cardRev := m.cardRev + 1, storedSpec := some (q.snapshot m),
    contractDigest := q.targetContractDigest m }

def SpecEdit.commitGate (q : SpecEdit) (m : MemberSlot) : Bool :=
  let spec := q.path == "spec.md"
  let holderOk := if m.claimedState then m.claim.held && q.holderTask == m.taskID else !m.claim.held
  (step CardManagement.M Bounds.cardParams (CardManagement.enc ⟨true, m.card.col, false, 0, 0, m.card.dec⟩)
    ⟨"putDocument", [boolV spec, boolV (q.digest == q.received), boolV true,
      boolV (q.expected == m.cardRev), boolV holderOk,
      boolV true, boolV spec, enumV 0, boolV q.approved,
      boolV (validTarget q.git.target)]⟩).isSome

def SpecEdit.authorized (q : SpecEdit) (b : Bounds) (m : MemberSlot) : Prop :=
  q.taskID = m.taskID ∧ q.expected = m.cardRev ∧ q.path = "spec.md" ∧ q.digest = q.received ∧
  validTarget q.git.target = true ∧ m.delivery.rrev ≤ m.cardRev ∧
  (q.git.target ≠ m.git.target → q.targetContractDigest m ≠ m.contractDigest) ∧
  (if m.claimedState then
    step ServerClaim.M b.claimParams (ServerClaim.enc m.claim)
      ⟨"write", [natV q.generation, natV q.tokenGen, boolV false]⟩ = some (ServerClaim.enc m.claim)
   else m.claim.held = false) ∧
  step CardLifecycle.M Bounds.cardParams (CardLifecycle.enc m.card)
    ⟨"update", [enumV (q.change m), boolV q.approved]⟩ = some (CardLifecycle.enc (q.apply m).card) ∧
  m.cardRev < 18446744073709551615 ∧ q.commitGate m = true ∧
  (q.body.map BoardText.original).getD q.received = q.received

instance (q : SpecEdit) (b : Bounds) (m : MemberSlot) : Decidable (q.authorized b m) := by
  unfold SpecEdit.authorized; infer_instance

def MemberSlot.identified (m : MemberSlot) : Bool := m.taskID != 0

structure BoardState where
  bounds : Bounds
  members : List MemberSlot
  specReceipts : List (SpecEdit × MemberSlot) := []

def goals (s : BoardState) := s.members.map (·.goal)

def BoardState.hasHandoffEdge (mt : BoardState) (pred succ : Nat) : Prop :=
  pred ≠ succ ∧
  (∃ m ∈ mt.members, m.taskID = pred ∧ m.handoffTo = some succ) ∧
  (∃ n ∈ mt.members, n.taskID = succ)

def BoardState.isHandoffPred (mt : BoardState) (id : Nat) : Prop :=
  ∃ succ, mt.hasHandoffEdge id succ

def BoardState.isHandoffSucc (mt : BoardState) (id : Nat) : Prop :=
  ∃ pred, mt.hasHandoffEdge pred id

theorem BoardState.hasHandoffEdge_distinct {mt : BoardState} {pred succ : Nat}
    (h : mt.hasHandoffEdge pred succ) : pred ≠ succ := h.1
def specAt (s : BoardState) (k : ScopedKey) := s.specReceipts.find? fun r => r.1.scopedKey == k
def freeReceipt (s : BoardState) (k : ScopedKey) : Bool := k.1 != 0 && (specAt s k).isNone

def setSlot (ms : List MemberSlot) (idx : Nat) (m' : MemberSlot) : List MemberSlot := ms.set idx m'
theorem setSlot_map_eq {α β : Type} (xs : List α) (idx : Nat) (x x' : α) (f : α → β)
    (hGet : xs[idx]? = some x) (hEq : f x' = f x) :
    (xs.set idx x').map f = xs.map f := by
  have hVal : xs[idx]'(List.getElem?_eq_some_iff.mp hGet).1 = x :=
    (List.getElem?_eq_some_iff.mp hGet).2
  apply List.ext_getElem (by simp)
  intro i hi1 hi2
  by_cases hIdx : i = idx
  · subst hIdx; simp [hEq, hVal]
  · simp [List.getElem_set_ne (Ne.symm hIdx)]

theorem mem_setSlot_iff {xs : List MemberSlot} {idx : Nat} {m' x : MemberSlot}
    (hMem : x ∈ xs.set idx m') : x = m' ∨ x ∈ xs := by
  obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp hMem
  by_cases hIdx : i = idx
  · subst hIdx; left; exact List.getElem_set_self hi
  · right; rw [List.getElem_set_ne (Ne.symm hIdx)]; exact List.getElem_mem (by simpa using hi)

structure SlotInv (s : BoardState) (m : MemberSlot) : Prop where
  colBound : m.card.col < 6 ∨ m.card.col = 7
  claimStBound : m.claim.st < 6 ∧ m.claim.st ≠ 1 ∧ m.claim.st ≠ 5
  claimGenBound : m.claim.gen ≤ s.bounds.maxClaimGen
  heldSync : m.claim.held = decide (m.card.col = 2 ∨ m.card.col = 3)
  unclaimedCol : m.claim.st = 0 → m.claim.held = false ∧ (m.card.col ≤ 1 ∨ m.card.col = 5)
  heldGenPos : m.claim.held = true → 1 ≤ m.claim.gen
  revPos : 1 ≤ m.cardRev
  nonArchivedProps : m.card.col ≠ 5 → m.card.exc = false ∧ m.archivedRecord = none
  archivedProps : m.card.col = 5 →
    m.goal = .cancel ∧ m.card.exc = true ∧ m.claim.held = false ∧
    m.archivedRecord = some cancelledRecord ∧ m.receiptGen = none ∧ m.receiptMemberGen = none
  cancelProps : m.goal = .cancel → m.card.col ≠ 4
  deliverProps : m.goal = .deliver →
    m.card.col ≠ 5 ∧
    (m.card.col = 4 → m.claim.held = false ∧ m.doneResult = some .completed ∧
      m.receiptGen.isSome ∧ m.receiptMemberGen = some m.claim.gen)

structure BoardInv (s : BoardState) : Prop where
  idsOrdered : (s.members.map (·.taskID)).Pairwise (· < ·)
  membersValid : ∀ m ∈ s.members, SlotInv s m

def edit (s : BoardState) (i : Nat) (m : MemberSlot) (q : SpecEdit) : BoardState :=
  {s with members := setSlot s.members i (q.apply m),
          specReceipts := s.specReceipts ++ [(q, q.apply m)]}

theorem edit_valid {s : BoardState} {i : Nat} {m : MemberSlot} (q : SpecEdit)
    (inv : BoardInv s) (slot : s.members[i]? = some m) :
    BoardInv (edit s i m q) := by
  constructor
  · unfold edit setSlot
    dsimp only
    rw [setSlot_map_eq _ _ _ _ _ slot (show (q.apply m).taskID = m.taskID from rfl)]
    exact inv.idsOrdered
  · intro n mem
    rcases mem_setSlot_iff mem with rfl | old
    · exact {inv.membersValid m (List.mem_of_getElem? slot) with revPos := Nat.succ_pos _}
    · exact {inv.membersValid n old with}

theorem edit_receipt {s : BoardState} (i : Nat) (q : SpecEdit) (m : MemberSlot)
    (fresh : freeReceipt s q.scopedKey = true) :
    specAt (edit s i m q) q.scopedKey = some (q,q.apply m) := by
  have h := Option.isNone_iff_eq_none.mp (Bool.and_eq_true _ _ |>.mp fresh).2
  unfold specAt at *
  simp only [edit,List.find?_append,h]
  simp

theorem edit_replay {s : BoardState} (i : Nat) (q : SpecEdit) (m : MemberSlot) {k v}
    (receipt : specAt s k = some v) : specAt (edit s i m q) k = some v := by
  unfold specAt at *
  simp [edit,List.find?_append,receipt]

def outcomes (s : BoardState) := if s.members.all (fun m =>
    match m.goal with
    | .cancel => m.card.col == 5 && m.archivedRecord == some cancelledRecord
    | .deliver => m.card.col == 4 && m.doneResult == some Result.completed &&
      m.receiptGen.isSome && m.receiptMemberGen == some m.claim.gen)
  then some (goals s) else none

end KanderFormal.Proofs.TaskBoard
