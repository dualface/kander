import KanderFormal.Proofs.ResidualLedger
import KanderFormal.Proofs.ResidualEffective
import KanderFormal.Proofs.CompletionEvidence
import KanderFormal.Proofs.ReviewAdvanceEvidence

namespace KanderFormal.Proofs.ResidualLedgerModel

open KanderFormal ResidualLedger ResidualEffective CompletionEvidence

def maxItems : Nat := 200
def maxTriage : Nat := 500
def uint64Limit : Nat := 2^64
def reservedPrefix : String := "00000000-"
def residualControlGroup : String := "00000000-residual-group"

inductive BoardCol where
  | backlog | todo | working | review | done | archived | trash
  deriving DecidableEq, Repr

def BoardCol.toKernel : BoardCol → Nat
  | .backlog | .todo => 0 | .working => 1 | .review => 2
  | .done => 3 | .archived => 4 | .trash => 5

inductive ItemSource where
  | record
  | review (runID findingID recordID dispStatus : String)
  | other (kind : String)
  deriving DecidableEq, Repr

def ItemSource.toKernel : ItemSource → Nat
  | .record => 0 | .review _ _ _ _ => 1 | .other _ => 2

structure LedgerItem where
  itemID : String
  taskID : String
  groupID : String
  source : ItemSource
  category : Nat
  text : String
  reason : String
  evidence : String
  recordedBy : String
  superseded : Bool
  seq : Nat
  deriving DecidableEq, Repr

structure LedgerTriage where
  recordID : String
  itemID : String
  state : Nat
  ref : String
  reason : String
  author : String
  authorKind : Nat
  decision : String
  acceptedFrom : Option String
  seq : Nat
  deriving DecidableEq, Repr

structure CardLedger where
  taskID : String
  next : Nat
  recorded : Bool
  items : List LedgerItem
  triage : List LedgerTriage
  deriving DecidableEq, Repr

structure ProjectLedger where
  activation : Option String
  seq : Nat
  boardCards : String → Option BoardCol
  cards : String → Option CardLedger
  taskIndex : List String

def updateMap {α : Type} (m : String → Option α) (k : String) (v : Option α) : String → Option α :=
  fun x => if x = k then v else m x

def initCard (taskID : String) : CardLedger := ⟨taskID, 1, false, [], []⟩

def cardOrInit (s : ProjectLedger) (taskID : String) : CardLedger :=
  match s.cards taskID with | some c => c | none => initCard taskID

def toEffAuthorKind : Nat → Nat
  | 1 => 0 | 2 => 1 | _ => 2

def toEffEntries (ts : List LedgerTriage) : List ResidualEffective.TriageEntry :=
  ts.map fun r => ⟨r.itemID, toEffAuthorKind r.authorKind, r.state, r.seq⟩

def itemEffSt (c : CardLedger) (itemID : String) : ResidualEffective.EffSt :=
  ResidualEffective.foldObserve itemID ResidualEffective.initEffSt (toEffEntries c.triage)

def itemEffectiveState (c : CardLedger) (itemID : String) : Nat :=
  ResidualEffective.effStateOf (itemEffSt c itemID)

def itemProposalPending (c : CardLedger) (itemID : String) : Bool :=
  let m := Machines.ResidualEffective.residualEffectiveMachine
  match eval ⟨m, fun _ => 2^32 - 1, ResidualEffective.enc (itemEffSt c itemID), [], []⟩ m.queries[1]!.body with
  | some (.scalar (.bool pending)) => pending
  | _ => false

theorem itemProposalPending_eq (c : CardLedger) (itemID : String) :
    itemProposalPending c itemID = ResidualEffective.pendingOf (itemEffSt c itemID) := by
  unfold itemProposalPending; dsimp only; rw [ResidualEffective.eval_proposalPending]; rfl

def latestAgentRec (itemID : String) : Option LedgerTriage → List LedgerTriage → Option LedgerTriage
  | cur, [] => cur
  | cur, r :: rs =>
    let cur' :=
      if r.itemID == itemID && r.authorKind == 1 then
        match cur with
        | none => some r
        | some prev => if r.seq > prev.seq then some r else some prev
      else cur
    latestAgentRec itemID cur' rs

def pendingProposalRec (c : CardLedger) (itemID : String) : Option LedgerTriage :=
  if itemProposalPending c itemID then latestAgentRec itemID none c.triage else none

def findItemOnCard (c : CardLedger) (itemID : String) : Option LedgerItem :=
  c.items.find? (fun it => it.itemID == itemID)

def findItem (s : ProjectLedger) (taskID itemID : String) : Option LedgerItem :=
  (s.cards taskID).bind (fun c => findItemOnCard c itemID)

def isLiveItem (s : ProjectLedger) (taskID itemID : String) : Bool :=
  match findItem s taskID itemID with | some it => !it.superseded | none => false

def counterRoomSteps (cur : Nat) : Nat → Bool
  | 0 => true
  | k + 1 => ResidualLedger.counterWritable64 cur && counterRoomSteps (cur + 1) k

theorem counterRoomSteps_iff (cur k : Nat) (hRange : cur < uint64Limit) :
    counterRoomSteps cur k = decide (cur + k < uint64Limit) := by
  induction k generalizing cur with
  | zero => simp [counterRoomSteps, hRange]
  | succ k ih =>
    unfold counterRoomSteps
    rw [ResidualLedger.checkCounter_uint64_iff cur hRange]
    by_cases h1 : cur + 1 < 2^64
    · simp only [h1, decide_true, Bool.true_and, ih (cur + 1) h1]
      exact decide_eq_decide.mpr (by omega)
    · simp [h1, show ¬ (cur + (k + 1) < uint64Limit) by unfold uint64Limit; omega]

def openActivationStep (s : ProjectLedger) (schemaOK stampValid : Bool) (newStamp : String) :
    Option ProjectLedger :=
  let res := ResidualLedger.runEvent 0 "openActivation" [boolV s.activation.isSome, boolV schemaOK, boolV stampValid]
  match ResidualLedger.activationOf res.1 with
  | some 1 => some { s with activation := some newStamp }
  | some 2 => some s
  | _ => none

def charsLt : List Char → List Char → Bool
  | [], [] => false
  | [], _ :: _ => true
  | _ :: _, [] => false
  | a :: as, b :: bs => if a == b then charsLt as bs else decide (a.toNat < b.toNat)

def strLt (a b : String) : Bool := charsLt a.toList b.toList

def insertSortedUnique (id : String) : List String → List String
  | [] => [id]
  | x :: xs =>
    if id == x then x :: xs
    else if strLt id x then id :: x :: xs
    else x :: insertSortedUnique id xs

def padItemNum (n : Nat) : String :=
  if n < 10 then "00" ++ toString n
  else if n < 100 then "0" ++ toString n
  else toString n

def makeItemID (taskID : String) (n : Nat) : String := taskID ++ "." ++ padItemNum n

def buildRecordItems (taskID groupID : String) (nextStart seqStart : Nat) :
    List Nat → List LedgerItem
  | [] => []
  | cat :: rest =>
    ⟨makeItemID taskID nextStart, taskID, groupID, .record, cat, "", "", "", "agent", false, seqStart + 1⟩ ::
      buildRecordItems taskID groupID (nextStart + 1) (seqStart + 1) rest

def applySupersede (grant : Bool) (items : List LedgerItem) : List LedgerItem :=
  items.map fun it =>
    let sup := ResidualLedger.supersedeOf
      (ResidualLedger.runEvent 0 "supersedeOnRecord" [boolV grant, enumV it.source.toKernel]).1
    if sup == some true then { it with superseded := true } else it

def hasPrefix (s p : String) : Bool := p.toList.isPrefixOf s.toList

def recordResidualsStep (s : ProjectLedger) (taskID groupID : String)
    (grant noneFlag : Bool) (cats : List Nat) : Option (ProjectLedger × List LedgerItem) :=
  match s.boardCards taskID with
  | none => none
  | some col =>
    let stRes := ResidualLedger.runEvent 0 "admitRecordState" [enumV col.toKernel]
    if ResidualLedger.rejectionOf stRes.1 != some 0 then none
    else
      let shRes := ResidualLedger.runEvent 0 "admitRecordShape"
        [boolV noneFlag, boolV (!cats.isEmpty), boolV (cats.length > maxItems)]
      if ResidualLedger.rejectionOf shRes.1 != some 0 then none
      else if !(cats.all fun cat => (ResidualLedger.runEvent 0 "admitRecordCategory" [enumV cat]).2) then none
      else
        let c := cardOrInit s taskID
        if !(ResidualLedger.runEvent 4294967295 "checkCardRecord"
          [boolV true, boolV (c.taskID == taskID), natV (hi32 c.next), natV (lo32 c.next)]).2 then none
        else if !(counterRoomSteps s.seq cats.length) then none
        else if !(counterRoomSteps c.next cats.length) then none
        else
          let c' : CardLedger :=
            { c with
              next := c.next + cats.length, recorded := true,
              items := applySupersede grant c.items ++ buildRecordItems taskID groupID c.next s.seq cats }
          let s' : ProjectLedger :=
            { s with
              seq := s.seq + cats.length, cards := updateMap s.cards taskID (some c'),
              taskIndex := insertSortedUnique taskID s.taskIndex }
          some (s', c'.items.filter fun it => !it.superseded)

structure ReviewDispInput where
  taskID : String
  runID : String
  findingID : String
  recordID : String
  status : String
  original : String
  basis : String
  evidencePath : String
  author : String
  abandoned : Bool
  unverifiable : Bool
  waived : Bool
  deferred : Bool
  rejected : Bool
  scope : Bool
  deriving DecidableEq, Repr

def ceAccepts (name : String) (facts : List Bool) : Bool :=
  (run Machines.CompletionEvidence.completionEvidenceMachine (fun _ => 0)
    (initial Machines.CompletionEvidence.completionEvidenceMachine (fun _ => 0))
    ⟨name, facts.map boolV⟩).2

def reviewCategoryOf (d : ReviewDispInput) : Option Nat :=
  let res := (run Machines.CompletionEvidence.completionEvidenceMachine (fun _ => 0)
    (initial Machines.CompletionEvidence.completionEvidenceMachine (fun _ => 0))
    ⟨"residualDisposition", [d.unverifiable, d.waived, d.deferred, d.rejected, d.scope].map boolV⟩).1
  match lookup "category" res with
  | some (.scalar (.enum 1)) => some 7
  | some (.scalar (.enum 2)) => some 8
  | some (.scalar (.enum 3)) => some 6
  | some (.scalar (.enum 4)) => some 9
  | _ => none

def hasReviewSnapshot (items : List LedgerItem) (runID findingID : String) : Bool :=
  items.any fun it =>
    match it.source with
    | .review r f _ _ => ceAccepts "sameResidual" [true, r == runID, f == findingID]
    | .record | .other _ => ceAccepts "sameResidual" [false, false, false]

def dispositionKey (d : ReviewDispInput) : String := d.findingID ++ "/" ++ d.taskID

def appendUniqueRunID (acc : List String) (r : String) : List String :=
  if acc.contains r then acc else acc ++ [r]

def distinctRunIDs (xs : List ReviewDispInput) : List String :=
  xs.foldl (fun acc d => appendUniqueRunID acc d.runID) []

def upsertLatestDispKey (d : ReviewDispInput) : List ReviewDispInput → List ReviewDispInput
  | [] => [d]
  | x :: xs => if dispositionKey x == dispositionKey d then d :: xs else x :: upsertLatestDispKey d xs

def insertSortedByDispKey (d : ReviewDispInput) : List ReviewDispInput → List ReviewDispInput
  | [] => [d]
  | x :: xs => if strLt (dispositionKey d) (dispositionKey x) then d :: x :: xs else x :: insertSortedByDispKey d xs

def sortByDispKey : List ReviewDispInput → List ReviewDispInput
  | [] => []
  | d :: rest => insertSortedByDispKey d (sortByDispKey rest)

def selectLatestRunDisps (runRecords : List ReviewDispInput) : List ReviewDispInput :=
  sortByDispKey (runRecords.foldl (fun acc d => upsertLatestDispKey d acc) [])

def selectLatestCardDisps (taskID : String) (history : List ReviewDispInput) : List ReviewDispInput :=
  let live := history.filter fun d => !d.abandoned
  (distinctRunIDs live).flatMap fun r =>
    (selectLatestRunDisps (live.filter fun d => d.runID == r)).filter fun d => d.taskID == taskID

def appendReviewDisps (taskID groupID : String) (seq : Nat) (c : CardLedger) :
    List ReviewDispInput → Option (Nat × CardLedger)
  | [] => some (seq, c)
  | d :: rest =>
    match reviewCategoryOf d with
    | none => appendReviewDisps taskID groupID seq c rest
    | some cat =>
      if hasReviewSnapshot c.items d.runID d.findingID then appendReviewDisps taskID groupID seq c rest
      else if ResidualLedger.counterWritable64 seq && ResidualLedger.counterWritable64 c.next then
        let it : LedgerItem := ⟨makeItemID taskID c.next, taskID, groupID,
          .review d.runID d.findingID d.recordID d.status, cat,
          d.original, d.basis, d.evidencePath, d.author, false, seq + 1⟩
        appendReviewDisps taskID groupID (seq + 1) { c with next := c.next + 1, items := c.items ++ [it] } rest
      else none

def stageDoneResidualsStep (s : ProjectLedger) (taskID groupID : String)
    (startedValid activationValid beforeActivation : Bool)
    (disps : List ReviewDispInput) : Option ProjectLedger :=
  let gateApplies := ceAccepts "residualApplies" [startedValid, activationValid, beforeActivation]
  let gateOK :=
    if gateApplies then
      ceAccepts "residualRecord"
        [(s.cards taskID).isSome, match s.cards taskID with | some c => c.recorded | none => false]
    else true
  if !gateOK then none
  else
    let c := cardOrInit s taskID
    match appendReviewDisps taskID groupID s.seq c (selectLatestCardDisps taskID disps) with
    | none => none
    | some (seq', c') =>
      if c' == c then some s
      else some { s with
        seq := seq', cards := updateMap s.cards taskID (some c'),
        taskIndex := insertSortedUnique taskID s.taskIndex }

structure TriageInput where
  taskID : String
  itemID : String
  state : Nat
  refTaskID : String
  ref : String
  reason : String
  labelValid : Bool
  deriving DecidableEq, Repr

def validateTriageInput (s : ProjectLedger) (e : TriageInput) : Bool :=
  let cardOpt := s.cards e.taskID
  let itemOpt := cardOpt.bind (fun c => findItemOnCard c e.itemID)
  let sup := match itemOpt with | some it => it.superseded | none => false
  let liveRes := ResidualLedger.runEvent 0 "admitLiveItem"
    [boolV true, boolV cardOpt.isSome, boolV itemOpt.isSome, boolV sup]
  if ResidualLedger.rejectionOf liveRes.1 != some 0 then false
  else
    let recRes := ResidualLedger.runEvent 0 "admitTriageRecord"
      [enumV e.state, boolV e.ref.isEmpty, boolV (s.boardCards e.ref).isSome, boolV (e.ref == e.itemID),
       boolV (isLiveItem s e.refTaskID e.ref), boolV e.labelValid, boolV (ReviewAdvanceEvidence.nonblank e.reason)]
    ResidualLedger.rejectionOf recRes.1 == some 0

def applyTriageList (authorKind : Nat) (author decision : String) :
    ProjectLedger → List (TriageInput × Option String) → ProjectLedger × List LedgerTriage
  | s, [] => (s, [])
  | s, (e, accFrom) :: rest =>
    let nextSeq := s.seq + 1
    let r : LedgerTriage :=
      ⟨"rec-" ++ toString nextSeq, e.itemID, e.state, e.ref, e.reason, author, authorKind, decision, accFrom, nextSeq⟩
    let c := cardOrInit s e.taskID
    let s1 := { s with seq := nextSeq, cards := updateMap s.cards e.taskID (some { c with triage := c.triage ++ [r] }) }
    let (sFinal, rs) := applyTriageList authorKind author decision s1 rest
    (sFinal, r :: rs)

def triageBatchStep (s : ProjectLedger) (authorKind : Nat) (author decision : String)
    (authorPresent decisionValid decisionNonblank : Bool)
    (entries : List TriageInput) : Option (ProjectLedger × List LedgerTriage) :=
  let aRes := ResidualLedger.runEvent 0 "admitTriageAuthor"
    [boolV false, enumV authorKind, boolV authorPresent, boolV decisionValid, boolV decisionNonblank]
  if ResidualLedger.rejectionOf aRes.1 != some 0 then none
  else
    let bRes := ResidualLedger.runEvent 0 "admitTriageBatch"
      [boolV entries.isEmpty, boolV (entries.length > maxTriage)]
    if ResidualLedger.rejectionOf bRes.1 != some 0 then none
    else if !(entries.all (validateTriageInput s)) then none
    else if !(counterRoomSteps s.seq entries.length) then none
    else some (applyTriageList authorKind author decision s (entries.map fun e => (e, none)))

def selectAcceptCandidates (s : ProjectLedger) (categories : List Nat)
    (taskFilter : Option String) (refTaskOf : String → String) (labelValid : String → Bool) :
    List (TriageInput × Option String) :=
  let tasks := match taskFilter with | some t => [t] | none => s.taskIndex
  tasks.flatMap fun tid =>
    match s.cards tid with
    | none => []
    | some c =>
      c.items.filterMap fun it =>
        let selRes := ResidualLedger.runEvent 0 "selectAcceptItem"
          [boolV it.superseded, boolV (!categories.isEmpty),
           boolV (categories.contains it.category), boolV (itemProposalPending c it.itemID)]
        if ResidualLedger.selectedOf selRes.1 == some true then
          match pendingProposalRec c it.itemID with
          | none => none
          | some prop =>
            some (⟨tid, it.itemID, prop.state, refTaskOf prop.ref, prop.ref, prop.reason, labelValid prop.ref⟩,
              some prop.recordID)
        else none

def acceptProposalsStep (s : ProjectLedger) (authorKind : Nat) (author decision : String)
    (authorPresent decisionValid decisionNonblank : Bool)
    (categories : List Nat) (taskFilter : Option String)
    (refTaskOf : String → String) (labelValid : String → Bool) :
    Option (ProjectLedger × List LedgerTriage) :=
  let aRes := ResidualLedger.runEvent 0 "admitTriageAuthor"
    [boolV true, enumV authorKind, boolV authorPresent, boolV decisionValid, boolV decisionNonblank]
  if ResidualLedger.rejectionOf aRes.1 != some 0 then none
  else if !(categories.all fun cat => (ResidualLedger.runEvent 0 "admitAnyCategory" [enumV cat]).2) then none
  else
    let cands := selectAcceptCandidates s categories taskFilter refTaskOf labelValid
    if !(cands.all fun p => validateTriageInput s p.1) then none
    else if !(counterRoomSteps s.seq cands.length) then none
    else some (applyTriageList authorKind author decision s cands)

def listResidualsView (s : ProjectLedger) (fState fSource : Nat)
    (taskFilter groupFilter : Option String) (categories : List Nat)
    (includeDeferred : Bool) : List LedgerItem :=
  let tasks := match taskFilter with | some t => [t] | none => s.taskIndex
  tasks.flatMap fun tid =>
    match s.cards tid with
    | none => []
    | some c =>
      c.items.filter fun it =>
        let taskMatch := match taskFilter with | some t => it.taskID == t | none => true
        let groupMatch := match groupFilter with | some g => it.groupID == g | none => true
        let sourceMatch := match fSource with | 0 => true | 1 => it.source.toKernel == 0 | 2 => it.source.toKernel == 1 | _ => false
        let selRes := ResidualLedger.runEvent 0 "selectListItem"
          [boolV it.superseded, boolV taskMatch, boolV groupMatch, boolV sourceMatch,
           boolV (!categories.isEmpty), boolV (categories.contains it.category),
           boolV (it.category == 6), boolV includeDeferred, boolV (categories.contains 6),
           enumV fState, enumV (itemEffectiveState c it.itemID)]
        ResidualLedger.selectedOf selRes.1 == some true

def readResidualDetail (s : ProjectLedger) (taskID itemID : String) :
    Option (LedgerItem × List LedgerTriage) :=
  (s.cards taskID).bind fun c =>
    (findItemOnCard c itemID).map fun it => (it, c.triage.filter fun r => r.itemID == itemID)

def pruneGroupStep (s : ProjectLedger) (groupName : String) : ProjectLedger :=
  if (ResidualLedger.runEvent 0 "pruneGroupEligible" [boolV true, boolV (hasPrefix groupName reservedPrefix)]).2 then
    { s with cards := fun _ => none, taskIndex := [] }
  else s

theorem activation_immutable_after_first_open (s : ProjectLedger)
    (hEmpty : s.activation = none) (st1 st2 : String) :
    ∃ s1, openActivationStep s true true st1 = some s1 ∧
      s1.activation = some st1 ∧
      openActivationStep s1 true true st2 = some s1 ∧
      openActivationStep s1 true false st2 = none ∧
      openActivationStep s1 false true st2 = none := by
  have h1 : ResidualLedger.activationOf (ResidualLedger.runEvent 0 "openActivation" [boolV false, boolV true, boolV true]).1 = some 1 := by decide
  have h2 : ResidualLedger.activationOf (ResidualLedger.runEvent 0 "openActivation" [boolV true, boolV true, boolV true]).1 = some 2 := by decide
  have h3 : ResidualLedger.activationOf (ResidualLedger.runEvent 0 "openActivation" [boolV true, boolV true, boolV false]).1 = some 3 := by decide
  have h4 : ResidualLedger.activationOf (ResidualLedger.runEvent 0 "openActivation" [boolV true, boolV false, boolV true]).1 = some 3 := by decide
  exact ⟨{ s with activation := some st1 }, by simp [openActivationStep, hEmpty, h1], rfl,
    by simp [openActivationStep, h2], by simp [openActivationStep, h3], by simp [openActivationStep, h4]⟩

theorem record_wrapUp_none_preserves_items (s : ProjectLedger) (taskID groupID : String)
    (col : BoardCol) (hCol : s.boardCards taskID = some col)
    (hWorkingOrReview : col = .working ∨ col = .review)
    (hCardValid : (cardOrInit s taskID).taskID = taskID ∧
      0 < (cardOrInit s taskID).next ∧ (cardOrInit s taskID).next < uint64Limit) :
    ∃ s' cur,
      recordResidualsStep s taskID groupID true true [] = some (s', cur) ∧
      s'.seq = s.seq ∧
      (s'.cards taskID).map CardLedger.recorded = some true ∧
      (s'.cards taskID).map CardLedger.next = some (cardOrInit s taskID).next ∧
      (s'.cards taskID).map CardLedger.items = some (cardOrInit s taskID).items := by
  have hApply : applySupersede true (cardOrInit s taskID).items = (cardOrInit s taskID).items := by
    unfold applySupersede
    induction (cardOrInit s taskID).items with
    | nil => rfl
    | cons it _ ih => simp only [List.map_cons, ih]; cases it.source <;> simp [ItemSource.toKernel, ResidualLedger.wrapUp_grant_never_supersedes]
  have hSt : ResidualLedger.rejectionOf (ResidualLedger.runEvent 0 "admitRecordState" [enumV col.toKernel]).1 = some 0 := by
    rcases hWorkingOrReview with rfl | rfl <;> decide
  have hSh : ResidualLedger.rejectionOf (ResidualLedger.runEvent 0 "admitRecordShape" [boolV true, boolV false, boolV false]).1 = some 0 := by decide
  have hCard : (ResidualLedger.runEvent 4294967295 "checkCardRecord"
      [boolV true, boolV ((cardOrInit s taskID).taskID == taskID),
       natV (hi32 (cardOrInit s taskID).next), natV (lo32 (cardOrInit s taskID).next)]).2 = true := by
    simpa [hi32, lo32, hCardValid.1, hCardValid.2.1] using
      ResidualLedger.checkCardRecord_spec true true (cardOrInit s taskID).next hCardValid.2.2
  let c := cardOrInit s taskID
  let c' : CardLedger := { c with recorded := true }
  let s' : ProjectLedger := { s with cards := updateMap s.cards taskID (some c'), taskIndex := insertSortedUnique taskID s.taskIndex }
  refine ⟨s', c'.items.filter (fun it => !it.superseded), ?_, rfl, by simp [s', c', updateMap], by simp [s', c', c, updateMap], by simp [s', c', c, updateMap]⟩
  unfold recordResidualsStep
  simp only [hCol, hSt, hSh, hCard, counterRoomSteps, hApply, buildRecordItems,
    List.isEmpty_nil, List.length_nil, Nat.not_lt_zero, decide_false,
    List.all_nil, List.append_nil, Nat.add_zero, bne_self_eq_false,
    Bool.false_eq_true, Bool.not_true, ↓reduceIte]
  rfl

theorem applySupersede_replace_preserves_review_and_history (items : List LedgerItem) :
    (applySupersede false items).length = items.length ∧
    (∀ it ∈ applySupersede false items,
      match it.source with
      | .record => it.superseded = true
      | .review _ _ _ _ => ∃ orig ∈ items, orig = it
      | .other _ => ∃ orig ∈ items, orig = it) := by
  have hs0 : ResidualLedger.supersedeOf (ResidualLedger.runEvent 0 "supersedeOnRecord" [boolV false, enumV 0]).1 = some true := by decide
  have hs1 : ResidualLedger.supersedeOf (ResidualLedger.runEvent 0 "supersedeOnRecord" [boolV false, enumV 1]).1 = some false := by decide
  have hs2 : ResidualLedger.supersedeOf (ResidualLedger.runEvent 0 "supersedeOnRecord" [boolV false, enumV 2]).1 = some false := by decide
  induction items with
  | nil => simp [applySupersede]
  | cons it _ ih =>
    refine ⟨by simp [applySupersede], fun x hx => ?_⟩
    simp only [applySupersede, List.map_cons, List.mem_cons] at hx
    rcases hx with rfl | hrest
    · cases hsrc : it.source <;> simp [ItemSource.toKernel, hsrc, hs0, hs1, hs2]
    · have h := ih.2 x hrest
      cases hxsrc : x.source with
      | record => simpa [hxsrc] using h
      | review _ _ _ _ | other _ => rw [hxsrc] at h; obtain ⟨orig, horig, rfl⟩ := h; exact ⟨orig, List.mem_cons_of_mem _ horig, rfl⟩

theorem record_seq_overflow_refused (s : ProjectLedger) (taskID groupID : String)
    (grant noneFlag : Bool) (cats : List Nat)
    (hRange : s.seq < uint64Limit) (hOver : uint64Limit ≤ s.seq + cats.length) :
    recordResidualsStep s taskID groupID grant noneFlag cats = none := by
  have hRoom : counterRoomSteps s.seq cats.length = false := by
    rw [counterRoomSteps_iff s.seq cats.length hRange]; exact decide_eq_false (by omega)
  unfold recordResidualsStep; cases s.boardCards taskID <;> simp [hRoom]

theorem record_next_overflow_refused (s : ProjectLedger) (taskID groupID : String)
    (grant noneFlag : Bool) (cats : List Nat)
    (hRange : (cardOrInit s taskID).next < uint64Limit)
    (hOver : uint64Limit ≤ (cardOrInit s taskID).next + cats.length) :
    recordResidualsStep s taskID groupID grant noneFlag cats = none := by
  have hRoom : counterRoomSteps (cardOrInit s taskID).next cats.length = false := by
    rw [counterRoomSteps_iff (cardOrInit s taskID).next cats.length hRange]; exact decide_eq_false (by omega)
  unfold recordResidualsStep; cases s.boardCards taskID <;> simp [hRoom]

theorem record_batch_limit_refused (s : ProjectLedger) (taskID groupID : String)
    (grant : Bool) (cats : List Nat) (hOver : maxItems < cats.length) :
    recordResidualsStep s taskID groupID grant false cats = none := by
  have hNonempty : (!cats.isEmpty) = true := by cases cats with | nil => simp [maxItems] at hOver | cons _ _ => rfl
  have hSh : ResidualLedger.rejectionOf (ResidualLedger.runEvent 0 "admitRecordShape" [boolV false, boolV true, boolV true]).1 = some 4 := by decide
  unfold recordResidualsStep; cases s.boardCards taskID <;> simp [hNonempty, decide_eq_true hOver, hSh]

theorem triage_batch_limit_refused (s : ProjectLedger) (authorKind : Nat)
    (author decision : String) (ap dv dnb : Bool) (entries : List TriageInput)
    (hOver : maxTriage < entries.length) :
    triageBatchStep s authorKind author decision ap dv dnb entries = none := by
  have hNotEmpty : entries.isEmpty = false := by cases entries with | nil => simp [maxTriage] at hOver | cons _ _ => rfl
  have hB : ResidualLedger.rejectionOf (ResidualLedger.runEvent 0 "admitTriageBatch" [boolV false, boolV true]).1 = some 11 := by decide
  unfold triageBatchStep; simp [hNotEmpty, decide_eq_true hOver, hB]

theorem triage_seq_overflow_refused (s : ProjectLedger) (authorKind : Nat)
    (author decision : String) (ap dv dnb : Bool) (entries : List TriageInput)
    (hRange : s.seq < uint64Limit) (hOver : uint64Limit ≤ s.seq + entries.length) :
    triageBatchStep s authorKind author decision ap dv dnb entries = none := by
  have hRoom : counterRoomSteps s.seq entries.length = false := by
    rw [counterRoomSteps_iff s.seq entries.length hRange]; exact decide_eq_false (by omega)
  unfold triageBatchStep; simp [hRoom]

theorem triage_batch_atomic_on_bad_entry (s : ProjectLedger) (authorKind : Nat)
    (author decision : String) (ap dv dnb : Bool) (entries : List TriageInput)
    (bad : TriageInput) (hMem : bad ∈ entries) (hBad : validateTriageInput s bad = false) :
    triageBatchStep s authorKind author decision ap dv dnb entries = none := by
  have hAll : entries.all (validateTriageInput s) = false :=
    Bool.eq_false_iff.mpr fun h => by have := List.all_eq_true.mp h bad hMem; rw [hBad] at this; contradiction
  unfold triageBatchStep; simp [hAll]

theorem done_gate_requires_record_when_active (s : ProjectLedger) (taskID groupID : String)
    (disps : List ReviewDispInput)
    (hUnrec : match s.cards taskID with | some c => c.recorded = false | none => True) :
    stageDoneResidualsStep s taskID groupID true true false disps = none := by
  have hApp : ceAccepts "residualApplies" [true, true, false] = true := by decide
  have hR0 : ceAccepts "residualRecord" [false, false] = false := by decide
  have hR1 : ceAccepts "residualRecord" [true, false] = false := by decide
  unfold stageDoneResidualsStep; rw [hApp]
  cases hc : s.cards taskID with
  | none => simp [hR0]
  | some c => rw [hc] at hUnrec; simp [hUnrec, hR1]

theorem snapshot_dedup_reuses_completion_evidence (taskID groupID : String) (seq : Nat)
    (c : CardLedger) (disps : List ReviewDispInput)
    (hPresent : ∀ d ∈ disps, reviewCategoryOf d ≠ none → hasReviewSnapshot c.items d.runID d.findingID = true) :
    appendReviewDisps taskID groupID seq c disps = some (seq, c) := by
  induction disps with
  | nil => rfl
  | cons d _ ih =>
    unfold appendReviewDisps
    cases hcat : reviewCategoryOf d with
    | none => exact ih (fun x hx hne => hPresent x (List.mem_cons_of_mem _ hx) hne)
    | some _ =>
      simp only [hPresent d List.mem_cons_self (by simp [hcat]), ↓reduceIte]
      exact ih (fun x hx hne => hPresent x (List.mem_cons_of_mem _ hx) hne)

private theorem upsertLatestDispKey_mem {d x : ReviewDispInput} {acc : List ReviewDispInput}
    (hx : x ∈ upsertLatestDispKey d acc) : x = d ∨ x ∈ acc := by
  induction acc with
  | nil => exact Or.inl (by simpa [upsertLatestDispKey] using hx)
  | cons _ _ ih =>
    unfold upsertLatestDispKey at hx; split at hx
    · exact (List.mem_cons.mp hx).elim Or.inl (fun h => Or.inr (List.mem_cons_of_mem _ h))
    · exact (List.mem_cons.mp hx).elim (fun h => Or.inr (h ▸ List.mem_cons_self))
        (fun h => (ih h).elim Or.inl (fun h' => Or.inr (List.mem_cons_of_mem _ h')))

private theorem insertSortedByDispKey_mem {d x : ReviewDispInput} {ys : List ReviewDispInput}
    (hx : x ∈ insertSortedByDispKey d ys) : x = d ∨ x ∈ ys := by
  induction ys with
  | nil => exact Or.inl (by simpa [insertSortedByDispKey] using hx)
  | cons _ _ ih =>
    unfold insertSortedByDispKey at hx; split at hx
    · exact List.mem_cons.mp hx
    · exact (List.mem_cons.mp hx).elim (fun h => Or.inr (h ▸ List.mem_cons_self))
        (fun h => (ih h).elim Or.inl (fun h' => Or.inr (List.mem_cons_of_mem _ h')))

private theorem sortByDispKey_mem {x : ReviewDispInput} {xs : List ReviewDispInput}
    (hx : x ∈ sortByDispKey xs) : x ∈ xs := by
  induction xs with
  | nil => cases hx
  | cons _ _ ih =>
    exact (insertSortedByDispKey_mem hx).elim (fun h => h ▸ List.mem_cons_self)
      (fun h => List.mem_cons_of_mem _ (ih h))

private theorem foldl_upsert_all {P : ReviewDispInput → Prop} (xs acc : List ReviewDispInput)
    (hAcc : ∀ x ∈ acc, P x) (hXs : ∀ x ∈ xs, P x) :
    ∀ x ∈ xs.foldl (fun a d => upsertLatestDispKey d a) acc, P x := by
  induction xs generalizing acc with
  | nil => exact hAcc
  | cons d _ ih =>
    exact ih _ (fun x hx => (upsertLatestDispKey_mem hx).elim (fun h => h ▸ hXs d List.mem_cons_self) (hAcc x))
      (fun x hx => hXs x (List.mem_cons_of_mem _ hx))

theorem selectLatestCardDisps_only_own_nonabandoned (taskID : String) (history : List ReviewDispInput) :
    ∀ d ∈ selectLatestCardDisps taskID history,
      d.abandoned = false ∧ d.taskID = taskID ∧ d ∈ history := fun d hd => by
  rcases List.mem_flatMap.mp hd with ⟨r, _, hdr⟩
  rcases List.mem_filter.mp hdr with ⟨hSel, hTid⟩
  have hInLive := foldl_upsert_all _ [] (fun _ h => by cases h) (fun _ h => h) d (sortByDispKey_mem hSel)
  rw [List.mem_filter, List.mem_filter] at hInLive
  exact ⟨by simpa using hInLive.1.2, beq_iff_eq.mp hTid, hInLive.1.1⟩

theorem appendReviewDisps_preserves_original_fields (taskID groupID : String) (seq seq' : Nat)
    (c c' : CardLedger) (disps : List ReviewDispInput)
    (hApp : appendReviewDisps taskID groupID seq c disps = some (seq', c')) :
    ∀ it ∈ c'.items, it ∈ c.items ∨
      ∃ d ∈ disps, ∃ cat, reviewCategoryOf d = some cat ∧
        it.source = .review d.runID d.findingID d.recordID d.status ∧
        it.category = cat ∧ it.text = d.original ∧ it.reason = d.basis ∧
        it.evidence = d.evidencePath ∧ it.recordedBy = d.author ∧ it.superseded = false := by
  induction disps generalizing seq c with
  | nil =>
    simp only [appendReviewDisps, Option.some.injEq, Prod.mk.injEq] at hApp
    rcases hApp with ⟨_, rfl⟩; exact fun _ hit => Or.inl hit
  | cons d _ ih =>
    unfold appendReviewDisps at hApp
    cases hcat : reviewCategoryOf d with
    | none =>
      rw [hcat] at hApp
      exact fun it hit => (ih seq c hApp it hit).elim Or.inl (fun ⟨d', hd', cat', hr⟩ => Or.inr ⟨d', List.mem_cons_of_mem _ hd', cat', hr⟩)
    | some cat =>
      rw [hcat] at hApp
      by_cases hDup : hasReviewSnapshot c.items d.runID d.findingID = true
      · simp only [hDup, ↓reduceIte] at hApp
        exact fun it hit => (ih seq c hApp it hit).elim Or.inl (fun ⟨d', hd', cat', hr⟩ => Or.inr ⟨d', List.mem_cons_of_mem _ hd', cat', hr⟩)
      · simp only [hDup, Bool.false_eq_true, ↓reduceIte] at hApp
        by_cases hRoom : (ResidualLedger.counterWritable64 seq && ResidualLedger.counterWritable64 c.next) = true
        · simp only [hRoom, ↓reduceIte] at hApp
          intro it hit
          rcases ih (seq + 1) _ hApp it hit with hIn | ⟨d', hd', cat', hr⟩
          · rcases (List.mem_append.mp hIn) with hOld | hNew
            · exact Or.inl hOld
            · rw [List.mem_singleton.mp hNew]
              exact Or.inr ⟨d, List.mem_cons_self, cat, hcat, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
          · exact Or.inr ⟨d', List.mem_cons_of_mem _ hd', cat', hr⟩
        · rw [ite_eq_right_iff.mpr (fun h => absurd h hRoom)] at hApp; cases hApp

theorem stageDone_preserves_latest_own_review_original (s s' : ProjectLedger)
    (taskID groupID : String) (sv av ba : Bool) (disps : List ReviewDispInput)
    (hStep : stageDoneResidualsStep s taskID groupID sv av ba disps = some s') :
    ∀ it ∈ (cardOrInit s' taskID).items,
      it ∈ (cardOrInit s taskID).items ∨
      ∃ d ∈ selectLatestCardDisps taskID disps, ∃ cat,
        d.abandoned = false ∧ d.taskID = taskID ∧ d ∈ disps ∧
        reviewCategoryOf d = some cat ∧
        it.source = .review d.runID d.findingID d.recordID d.status ∧
        it.category = cat ∧ it.text = d.original ∧ it.reason = d.basis ∧
        it.evidence = d.evidencePath ∧ it.recordedBy = d.author ∧
        it.superseded = false := by
  unfold stageDoneResidualsStep at hStep; dsimp only at hStep
  cases hGate : (if ceAccepts "residualApplies" [sv, av, ba] = true then
      ceAccepts "residualRecord" [(s.cards taskID).isSome, match s.cards taskID with | some c => c.recorded | none => false]
    else true) with
  | false => simp [hGate] at hStep
  | true =>
    simp only [hGate, Bool.not_true, Bool.false_eq_true, ↓reduceIte] at hStep
    cases hApp : appendReviewDisps taskID groupID s.seq (cardOrInit s taskID) (selectLatestCardDisps taskID disps) with
    | none => rw [hApp] at hStep; cases hStep
    | some pair =>
      rcases pair with ⟨seq', c'⟩; rw [hApp] at hStep; dsimp only at hStep
      split at hStep
      · injection hStep with hEq; subst hEq; exact fun _ hit => Or.inl hit
      · injection hStep with hEq; subst hEq
        intro it hit
        have hCard : cardOrInit { s with seq := seq', cards := updateMap s.cards taskID (some c'), taskIndex := insertSortedUnique taskID s.taskIndex } taskID = c' := by
          simp [cardOrInit, updateMap]
        rw [hCard] at hit
        rcases appendReviewDisps_preserves_original_fields taskID groupID s.seq seq'
          (cardOrInit s taskID) c' (selectLatestCardDisps taskID disps) hApp it hit with hOld | ⟨d, hd, cat, hfields⟩
        · exact Or.inl hOld
        · have hOwn := selectLatestCardDisps_only_own_nonabandoned taskID disps d hd
          exact Or.inr ⟨d, hd, cat, hOwn.1, hOwn.2.1, hOwn.2.2, hfields⟩

theorem prune_preserves_residual_ledger (s : ProjectLedger) :
    pruneGroupStep s residualControlGroup = s := by
  have hPre : hasPrefix residualControlGroup reservedPrefix = true := by decide
  have hElig : (ResidualLedger.runEvent 0 "pruneGroupEligible" [boolV true, boolV true]).2 = false := by decide
  simp [pruneGroupStep, hPre, hElig]

def audited : List Lean.Name := [
  ``itemProposalPending_eq,
  ``counterRoomSteps_iff,
  ``activation_immutable_after_first_open,
  ``record_wrapUp_none_preserves_items,
  ``applySupersede_replace_preserves_review_and_history,
  ``record_seq_overflow_refused,
  ``record_next_overflow_refused,
  ``record_batch_limit_refused,
  ``triage_batch_limit_refused,
  ``triage_seq_overflow_refused,
  ``triage_batch_atomic_on_bad_entry,
  ``done_gate_requires_record_when_active,
  ``snapshot_dedup_reuses_completion_evidence,
  ``selectLatestCardDisps_only_own_nonabandoned,
  ``appendReviewDisps_preserves_original_fields,
  ``stageDone_preserves_latest_own_review_original,
  ``prune_preserves_residual_ledger
]

end KanderFormal.Proofs.ResidualLedgerModel
