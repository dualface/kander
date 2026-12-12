import KanderFormal.Proofs.UnifiedWorkflowControl
import KanderFormal.Proofs.UnifiedWorkflowCoupling
import KanderFormal.Proofs.MultiTakeoverProgress
import KanderFormal.Proofs.StartOrderWorkerProgress

namespace KanderFormal.Proofs.UnifiedWorkflow
open KanderFormal MultiTakeoverModel MultiTakeoverProgress StartOrderWorkerProgress

inductive ExecutionAction where
  | start (revision : Nat) (chain : Bool)
  | confirm (fence : Nat) (matching session : Bool)
  | unresolve (fence revision : Nat) (launcher window : Bool)
  | adopt (fence : Nat) (decision identity : Bool)
  | rollback (fence revision : Nat) (launcher toTodo : Bool) (restoredKind restoredStatus : Nat)
  | window (fence : Nat)
  | session (fence : Nat)
  | workspace (fence revision : Nat) (remote currentBranch : Bool)

def ExecutionAction.event : ExecutionAction → Event
  | .start r chain => ⟨"start", [natV r, boolV chain]⟩
  | .confirm f m s => ⟨"confirm", [natV f, boolV m, boolV s]⟩
  | .unresolve f r l w => ⟨"unresolve", [natV f, natV r, boolV l, boolV w]⟩
  | .adopt f d i => ⟨"adopt", [natV f, boolV d, boolV i]⟩
  | .rollback f r l t k s => ⟨"rollback", [natV f, natV r, boolV l, boolV t, enumV k, enumV s]⟩
  | .window f | .session f => ⟨"field", [natV f, boolV true]⟩
  | .workspace f _ _ _ => ⟨"field", [natV f, boolV true]⟩

def ExecutionAction.admitted (s : State) : ExecutionAction → Bool
  | .workspace _ r remote current =>
    remote && current && r != 0 && lookup "rev" s == some (natV r) &&
      (lookup "status" s == some (enumV 1) || lookup "status" s == some (enumV 3))
  | _ => true

structure ExecutionRequest where
  index : Nat
  taskID : Nat
  generation : Nat
  tokenGeneration : Nat
  action : ExecutionAction

def ExecutionAction.undo : ExecutionAction → Bool
  | .rollback .. => true
  | _ => false

def ExecutionAction.confirming : ExecutionAction → Bool
  | .confirm .. => true
  | _ => false

/-- An order, if present, belongs to the head task only. Equal generation
numbers on siblings confer no authority over the head's worker. -/
structure OrderResult (params : Params) (auth : UserAuthorization) (mt : MultiState)
    (s : JointState) where
  next : JointState
  transition : next = s ∨ ((∃ m, mt.members.head? = some m ∧ m.inGroup = true ∧ m.claim = s.claim) ∧
    JointStep params auth s next)

def settleOrder (pm : Params) (auth : UserAuthorization) (mt : MultiState)
    (s : JointState) (q : ExecutionRequest) (m : MemberSlot)
    (slot : mt.members[q.index]? = some m) : Option (OrderResult pm auth mt s) := by
  have skip : OrderResult pm auth mt s := ⟨s, .inl rfl⟩
  by_cases idx : q.index = 0
  · by_cases absent : s.ord.st = 0
    · exact some skip
    by_cases done : 3 ≤ s.ord.st
    · exact if s.ord.bgen == q.generation && q.action.undo then none else some skip
    by_cases ok : m.inGroup = true ∧ ServerClaim.enc m.claim = ServerClaim.enc s.claim ∧
        s.receiptGen = q.generation ∧ s.ord.bgen = q.generation ∧ s.ord.bgen ≠ 0
    · have head : mt.members.head? = some m := by
        rw [List.head?_eq_getElem?, ← idx]; exact slot
      have bound := And.intro head (And.intro ok.1 (ServerClaim.enc_inj ok.2.1))
      by_cases undo : q.action.undo = true
      · let cl : ServerClaim.Cl := ⟨false, 4, s.claim.gen, s.claim.live⟩
        let ord : StartOrder.Ord := ⟨4, s.ord.bgen⟩
        by_cases h : (s.child = .fresh ∨ s.child = .recovery) ∧
            (s.receipt = .claimPending ∨
              (s.receipt = .launching ∧ s.commandSent = false ∧ s.windowRecorded = false)) ∧
            s.agentStartedCount = 0 ∧
            step ServerClaim.M pm (ServerClaim.enc s.claim)
              ⟨"rollback", [natV s.receiptGen, natV s.receiptGen]⟩ = some (ServerClaim.enc cl) ∧
            step StartOrder.M pm (StartOrder.enc s.ord)
              ⟨"rollback", [natV s.receiptGen]⟩ = some (StartOrder.enc ord)
        · exact some ⟨_, .inr ⟨⟨_, bound⟩, .childRollbackUnlaunched (cl' := cl) (ord' := ord)
            h.1 h.2.1 ok.2.2.2.2 h.2.2.1 h.2.2.2.1 h.2.2.2.2⟩⟩
        · exact none
      by_cases confirming : q.action.confirming = true
      · let ord : StartOrder.Ord := ⟨3, s.ord.bgen⟩
        by_cases h : s.child = .fresh ∧ s.receipt = .launching ∧ s.agentStartedCount = 1 ∧
            step ServerClaim.M pm (ServerClaim.enc s.claim)
              ⟨"write", [natV s.receiptGen, natV s.receiptGen, boolV false]⟩ = some (ServerClaim.enc s.claim) ∧
            step StartOrder.M pm (StartOrder.enc s.ord)
              ⟨"confirm", [natV s.receiptGen]⟩ = some (StartOrder.enc ord)
        · exact some ⟨_, .inr ⟨⟨_, bound⟩, .childConfirmOnServer (cl' := s.claim) (ord' := ord)
            h.1 h.2.1 h.2.2.1 h.2.2.2.1 h.2.2.2.2⟩⟩
        · exact none
      exact some skip
    · exact none
  · exact some skip

def revisionOf (s : State) : Nat :=
  match lookup "rev" s with
  | some (.scalar (.nat n)) => n
  | _ => 0

def runLedger (pm : Params) (boundOrder : Bool) (r : ExecutionRequest) (m : MemberSlot) (prior : Option ExecutionRecord) :
    Option ExecutionRecord := do
  let e := r.action.event
  let ledger := Machines.ExecutionLedger.executionLedgerMachine
  let (before, launch) ← match r.action with
    | .start revision _ => do
      guard (revision + 1 == m.cardRev && m.card.col == 2)
      let s ← match prior with
        | none => some (initial ledger pm)
        | some old => if old.generation < r.generation then some old.ledger else none
      pure (s, m.cardRev)
    | _ => do
      let old ← prior
      guard (old.generation == r.generation && revisionOf old.ledger == m.cardRev)
      guard (old.boundOrder == boundOrder)
      if r.action.undo then guard (old.launchRevision == m.cardRev && m.card.col == 2 &&
        !m.dispatch.bound && m.delivery.rgen != r.generation)
      pure (old.ledger, old.launchRevision)
  guard (r.action.admitted before)
  let after ← step ledger pm before e
  return ⟨r.generation, launch, boundOrder, after⟩

def changeSlot (m : MemberSlot) (undo : Bool) (rev : Nat) : MemberSlot :=
  if undo then { m with card := { m.card with col := 1 }, cardRev := rev, claim := ⟨false, 4, m.claim.gen, m.claim.live⟩ }
  else { m with cardRev := rev }

structure ExecutionCommit (pm : Params) (auth : UserAuthorization) (mt : MultiState)
    (s : JointState) (r : ExecutionRequest) where
  member : MemberSlot
  slot : mt.members[r.index]? = some member
  identity : member.taskID = r.taskID
  working : member.card.col = 2 ∨ member.card.col = 3
  record : ExecutionRecord
  positive : 1 ≤ revisionOf record.ledger
  order : OrderResult pm auth mt s

def executeTask (lp pm : Params) (auth : UserAuthorization) (mt : MultiState)
    (s : JointState) (c : ControlPlaneState) (r : ExecutionRequest) :
    Option (ExecutionCommit pm auth mt s r) :=
  match h : mt.members[r.index]? with
  | none => none
  | some m =>
    if w : m.card.col = 2 ∨ m.card.col = 3 then
      if id : m.taskID = r.taskID then
        if step ServerClaim.M mt.bounds.claimParams (ServerClaim.enc m.claim)
            ⟨"write", [natV r.generation, natV r.tokenGeneration, boolV false]⟩ == some (ServerClaim.enc m.claim) &&
          (!r.action.undo || step ServerClaim.M mt.bounds.claimParams (ServerClaim.enc m.claim)
            ⟨"rollback", [natV r.generation, natV r.tokenGeneration]⟩ ==
            some (ServerClaim.enc ⟨false, 4, m.claim.gen, m.claim.live⟩)) then do
          let boundOrder := r.index == 0 && s.ord.bgen == r.generation
          let rec' ← runLedger lp boundOrder r m (c.execution r.taskID)
          let order ← settleOrder pm auth mt s r m h
          if pos : 1 ≤ revisionOf rec'.ledger then
            some ⟨m, h, id, w, rec', pos, order⟩
          else none
        else none
      else none
    else none

namespace ExecutionCommit
variable {pm : Params} {auth : UserAuthorization} {mt : MultiState} {s : JointState}
  {r : ExecutionRequest} (x : ExecutionCommit pm auth mt s r)

def updated := changeSlot x.member r.action.undo (revisionOf x.record.ledger)

def board : MultiState := { mt with members := setSlot mt.members r.index x.updated }

def store (c : ControlPlaneState) : ControlPlaneState :=
  { c with execution := fun id => if id = r.taskID then some x.record else c.execution id }

theorem sibling_unchanged (i : Nat) (other : i ≠ r.index) :
    x.board.members[i]? = mt.members[i]? := by
  simp [board, setSlot, List.getElem?_set_ne other.symm]

theorem rollback_restores_todo (undo : r.action.undo = true) :
    x.board.members[r.index]? = some x.updated ∧
    x.updated.taskID = r.taskID ∧ x.updated.card.col = 1 ∧
    x.updated.claim.held = false ∧ x.updated.claim.st = 4 ∧
    x.updated.claim.gen = x.member.claim.gen := by
  have valid := (List.getElem?_eq_some_iff.mp x.slot).1
  simp [board, setSlot, valid, updated, changeSlot, undo, x.identity]

theorem preserve (inv : MultiInv mt) :
    MultiInv x.board ∧ goals x.board = goals mt := by
  have goal : x.updated.goal = x.member.goal := by unfold updated changeSlot; split <;> rfl
  have id : x.updated.taskID = x.member.taskID := by unfold updated changeSlot; split <;> rfl
  refine ⟨{ inv with idsOrdered := ?_, membersValid := ?_ },
    setSlot_map_eq _ _ _ x.updated (·.goal) x.slot goal⟩
  · unfold board
    dsimp only [setSlot]
    rw [setSlot_map_eq _ _ _ x.updated (·.taskID) x.slot id]
    exact inv.idsOrdered
  · intro n hn
    rcases mem_setSlot_iff hn with rfl | old
    · have old := inv.membersValid x.member (List.mem_of_getElem? x.slot)
      have working := x.working
      unfold updated changeSlot
      split
      · exact { old with
          colBound := by simp
          claimStBound := by simp
          heldSync := rfl
          unclaimedCol := by intro h; cases h
          heldGenPos := by intro h; cases h
          revPos := x.positive
          nonArchivedProps := fun _ => old.nonArchivedProps (by omega)
          archivedProps := by intro h; cases h
          cancelProps := by intro _ h; cases h
          deliverProps := by intro _; exact ⟨by simp, by intro h; cases h⟩ }
      · exact { old with revPos := x.positive }
    · exact { inv.membersValid n old with }

end ExecutionCommit

structure PrepareRequest where
  input : ReviewInput
  client : Nat
  writerHash : Nat
  roleAllowed : Bool
  requirements : Nat

def PrepareRequest.batch (q : PrepareRequest) : RuntimeBatch :=
  ⟨q.input.planID, q.input.revision, q.requirements, q.input.cards.map Prod.fst⟩

def frozenAt (c : ControlPlaneState) (id : Nat) : Option FrozenRun :=
  (c.prepared id).map (·.frozen)

/-- Freeze the active batch's members, versions and standing generations.
Read the authoritative window again even on retries. -/
def checkBatch (mt : MultiState) (r : PlanRoster) (i : ReviewInput) : Bool :=
  i.planID == r.planID && i.revision == r.window.revision &&
  r.window.expected == r.window.revision && !i.cards.isEmpty &&
  i.cards.map Prod.fst == r.window.memberIDs.filter (fun id => !r.window.excluded id) &&
  i.cards.all fun (id, rev, gen) =>
    (activeIDs mt (some r)).contains id && mt.members.any fun m =>
      m.taskID == id && m.card.col == 3 && m.cardRev == rev && m.claim.gen == gen &&
      m.claim.held && m.claim.st == 2 && m.claim.live

def prepareRuntime (mt : MultiState) (roster : Option PlanRoster) (c : ControlPlaneState)
    (q : PrepareRequest) : Option PreparedRun := do
  let r ← roster
  let i := q.input
  let ids := i.runID != 0 && i.batch != 0 && i.role != 0 && i.digest != 0 &&
    q.client != 0 && q.writerHash != 0
  let cards := checkBatch mt r i
  let batch := c.batches i.batch
  let sameBatch := batch == some q.batch
  let machine := Machines.ReviewRun.reviewRunMachine
  let params : Params := fun _ => 0
  match c.prepared i.runID with
  | none =>
    let run ← step machine params (initial machine params)
      ⟨"create", [ids, cards, batch.isNone || sameBatch, q.roleAllowed].map boolV⟩
    return ⟨⟨i, run⟩, q.client, q.writerHash⟩
  | some old =>
    guard (old.client == q.client && old.writerHash == q.writerHash)
    let _ ← step machine params old.frozen.run
      ⟨"retry", [ids, cards, old.frozen.input == i, batch.isSome, sameBatch].map boolV⟩
    return old

def publishRun (c : ControlPlaneState) (q : PrepareRequest) (run : PreparedRun) : ControlPlaneState :=
  { c with
    prepareCount := match c.prepared q.input.runID with
      | some _ => c.prepareCount
      | none => c.prepareCount + 1
    prepared := match c.prepared q.input.runID with
      | some _ => c.prepared
      | none => fun id => if id = q.input.runID then some run else c.prepared id
    batches := match c.prepared q.input.runID with
      | some _ => c.batches
      | none => fun id => if id = q.input.batch then some q.batch else c.batches id }

theorem retry_no_rewrite {c : ControlPlaneState} {q : PrepareRequest} {old : PreparedRun}
    (found : c.prepared q.input.runID = some old) (run : PreparedRun) : publishRun c q run = c := by
  simp [publishRun, found]

end KanderFormal.Proofs.UnifiedWorkflow
