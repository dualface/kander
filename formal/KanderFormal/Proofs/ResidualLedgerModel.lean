import KanderFormal.Proofs.ResidualLedger
import KanderFormal.Proofs.ResidualEffective
import KanderFormal.Proofs.CompletionEvidence
import KanderFormal.Proofs.ReviewAdvanceEvidence

/-!
Multi-card, batch-atomic residual ledger model driven directly by the generated
`ResidualLedger`, `ResidualEffective`, and `CompletionEvidence` kernels:
write-once activation, ordinary/wrap-up recording, finite `uint64` & batch
bounds, per-run `FindingID/TaskID`-sorted review snapshots preserving originals,
batch-atomic triage/acceptance with cross-card validation, and archive-prune
exemption for `00000000-residual-group`.
-/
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
  | .backlog | .todo => 0
  | .working => 1
  | .review => 2
  | .done => 3
  | .archived => 4
  | .trash => 5

inductive ItemSource where
  | record
  | review (runID findingID recordID dispStatus : String)
  | other (kind : String)
  deriving DecidableEq, Repr

def ItemSource.toKernel : ItemSource → Nat
  | .record => 0
  | .review _ _ _ _ => 1
  | .other _ => 2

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
  authorKind : Nat   -- 1 = agent, 2 = human, 3 = leader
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

def initCard (taskID : String) : CardLedger :=
  ⟨taskID, 1, false, [], []⟩

def cardOrInit (s : ProjectLedger) (taskID : String) : CardLedger :=
  match s.cards taskID with
  | some c => c
  | none => initCard taskID

/-- Map `ResidualLedger` authorKind (1=agent, 2=human, 3=leader) to
`ResidualEffective` authorKind (0=agent, 1=human, 2=leader). -/
def toEffAuthorKind : Nat → Nat
  | 1 => 0
  | 2 => 1
  | _ => 2

def toEffEntries (ts : List LedgerTriage) : List ResidualEffective.TriageEntry :=
  ts.map fun r => ⟨r.itemID, toEffAuthorKind r.authorKind, r.state, r.seq⟩

/-- Compute `(effectiveState, proposalPending)` of `itemID` on card `c` via the
generated `ResidualEffective` kernel reduction. -/
def itemEffSt (c : CardLedger) (itemID : String) : ResidualEffective.EffSt :=
  ResidualEffective.foldObserve itemID ResidualEffective.initEffSt (toEffEntries c.triage)

def itemEffectiveState (c : CardLedger) (itemID : String) : Nat :=
  ResidualEffective.effStateOf (itemEffSt c itemID)

def itemProposalPending (c : CardLedger) (itemID : String) : Bool :=
  let m := Machines.ResidualEffective.residualEffectiveMachine
  let st := ResidualEffective.enc (itemEffSt c itemID)
  match eval ⟨m, fun _ => 2^32 - 1, st, [], []⟩ m.queries[1]!.body with
  | some (.scalar (.bool pending)) => pending
  | _ => false

theorem itemProposalPending_eq (c : CardLedger) (itemID : String) :
    itemProposalPending c itemID = ResidualEffective.pendingOf (itemEffSt c itemID) := by
  unfold itemProposalPending
  dsimp only
  rw [ResidualEffective.eval_proposalPending]
  rfl

/-- Return the latest `agent` proposal record for `itemID` when `itemProposalPending`
holds (strict `>` scan order, matching `effectiveResidual`). -/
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

/-- Find an item across `s.cards` by `(taskID, itemID)` and check whether it is
live (`!superseded`). -/
def findItemOnCard (c : CardLedger) (itemID : String) : Option LedgerItem :=
  c.items.find? (fun it => it.itemID == itemID)

def findItem (s : ProjectLedger) (taskID itemID : String) : Option LedgerItem :=
  (s.cards taskID).bind (fun c => findItemOnCard c itemID)

def isLiveItem (s : ProjectLedger) (taskID itemID : String) : Bool :=
  match findItem s taskID itemID with
  | some it => !it.superseded
  | none => false

/-- Check `uint64` counter headroom for `count` sequential allocations using
`ResidualLedger.counterWritable64` at every step. -/
def counterRoomSteps (cur : Nat) : Nat → Bool
  | 0 => true
  | k + 1 => ResidualLedger.counterWritable64 cur && counterRoomSteps (cur + 1) k

theorem counterRoomSteps_iff (cur k : Nat) (hRange : cur < uint64Limit) :
    counterRoomSteps cur k = decide (cur + k < uint64Limit) := by
  induction k generalizing cur with
  | zero => simp [counterRoomSteps, hRange]
  | succ k ih =>
    unfold counterRoomSteps
    have hR : cur < 2^64 := hRange
    rw [ResidualLedger.checkCounter_uint64_iff cur hR]
    by_cases h1 : cur + 1 < 2^64
    · simp only [h1, decide_true, Bool.true_and]
      rw [ih (cur + 1) h1]
      have heq : (cur + 1 + k < uint64Limit) ↔ (cur + (k + 1) < uint64Limit) := by omega
      simp [heq]
    · have h2 : ¬ (cur + (k + 1) < uint64Limit) := by unfold uint64Limit; omega
      simp [h1, h2]

/-- Project activation step driven by `ResidualLedger.openActivation`. -/
def openActivationStep (s : ProjectLedger) (schemaOK stampValid : Bool) (newStamp : String) :
    Option ProjectLedger :=
  let res := ResidualLedger.runEvent 0 "openActivation"
    [boolV s.activation.isSome, boolV schemaOK, boolV stampValid]
  match ResidualLedger.activationOf res.1 with
  | some 1 => some { s with activation := some newStamp }
  | some 2 => some s
  | _ => none

/-- Pure kernel-reducible lexicographic comparison on `Char` lists and `String`,
matching Go's `slices.Sort([]string)` on ASCII task IDs and disposition keys. -/
def charsLt : List Char → List Char → Bool
  | [], [] => false
  | [], _ :: _ => true
  | _ :: _, [] => false
  | a :: as, b :: bs => if a == b then charsLt as bs else decide (a.toNat < b.toNat)

def strLt (a b : String) : Bool :=
  charsLt a.toList b.toList

/-- Insert `id` into a sorted, deduplicated `taskIndex` (matching Go's
`residualLedger.flush` + `slices.Sort(index.Tasks)`). -/
def insertSortedUnique (id : String) : List String → List String
  | [] => [id]
  | x :: xs =>
    if id == x then x :: xs
    else if strLt id x then id :: x :: xs
    else x :: insertSortedUnique id xs

/-- Zero-pad item sequence numbers to at least 3 digits (matching Go's
`fmt.Sprintf("%s.%03d", c.TaskID, n)` in `internal/board/residual.go`). -/
def padItemNum (n : Nat) : String :=
  if n < 10 then "00" ++ toString n
  else if n < 100 then "0" ++ toString n
  else toString n

/-- Completion record step driven by `ResidualLedger` guards. -/
def makeItemID (taskID : String) (n : Nat) : String :=
  taskID ++ "." ++ padItemNum n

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

/-- Pure kernel-reducible prefix check (unlike `@[extern]` `String.startsWith`). -/
def hasPrefix (s p : String) : Bool :=
  p.toList.isPrefixOf s.toList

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
          let oldItems := applySupersede grant c.items
          let added := buildRecordItems taskID groupID c.next s.seq cats
          let c' : CardLedger := { c with
            next := c.next + cats.length
            recorded := true
            items := oldItems ++ added }
          let idx' := insertSortedUnique taskID s.taskIndex
          let s' : ProjectLedger := { s with
            seq := s.seq + cats.length
            cards := updateMap s.cards taskID (some c')
            taskIndex := idx' }
          some (s', c'.items.filter fun it => !it.superseded)

/-- Review disposition record for `snapshotReviewResiduals` on `move done`,
carrying the full immutable disposition identity and original text/basis/path
preserved across archival (`internal/board/residual_completion.go`). -/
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

/-- Run a `CompletionEvidence` guard event on boolean arguments. -/
def ceAccepts (name : String) (facts : List Bool) : Bool :=
  (run Machines.CompletionEvidence.completionEvidenceMachine (fun _ => 0)
    (initial Machines.CompletionEvidence.completionEvidenceMachine (fun _ => 0))
    ⟨name, facts.map boolV⟩).2

/-- Map `CompletionEvidence.residualDisposition` enum output (1..4) to
`ResidualLedger` review category indices (6..9). -/
def reviewCategoryOf (d : ReviewDispInput) : Option Nat :=
  let res := (run Machines.CompletionEvidence.completionEvidenceMachine (fun _ => 0)
    (initial Machines.CompletionEvidence.completionEvidenceMachine (fun _ => 0))
    ⟨"residualDisposition", [d.unverifiable, d.waived, d.deferred, d.rejected, d.scope].map boolV⟩).1
  match lookup "category" res with
  | some (.scalar (.enum 1)) => some 7  -- review-unverifiable
  | some (.scalar (.enum 2)) => some 8  -- accepted-risk
  | some (.scalar (.enum 3)) => some 6  -- review-deferred
  | some (.scalar (.enum 4)) => some 9  -- out-of-scope-finding
  | _ => none

def hasReviewSnapshot (items : List LedgerItem) (runID findingID : String) : Bool :=
  items.any fun it =>
    match it.source with
    | .review r f _ _ =>
      ceAccepts "sameResidual" [true, r == runID, f == findingID]
    | .record | .other _ =>
      ceAccepts "sameResidual" [false, false, false]

/-- Production disposition key `FindingID + "/" + TaskID` (`review_disposition.go:79`). -/
def dispositionKey (d : ReviewDispInput) : String :=
  d.findingID ++ "/" ++ d.taskID

def appendUniqueRunID (acc : List String) (r : String) : List String :=
  if acc.contains r then acc else acc ++ [r]

def distinctRunIDs (xs : List ReviewDispInput) : List String :=
  xs.foldl (fun acc d => appendUniqueRunID acc d.runID) []

def upsertLatestDispKey (d : ReviewDispInput) : List ReviewDispInput → List ReviewDispInput
  | [] => [d]
  | x :: xs =>
    if dispositionKey x == dispositionKey d then d :: xs
    else x :: upsertLatestDispKey d xs

def insertSortedByDispKey (d : ReviewDispInput) : List ReviewDispInput → List ReviewDispInput
  | [] => [d]
  | x :: xs =>
    if strLt (dispositionKey d) (dispositionKey x) then d :: x :: xs
    else x :: insertSortedByDispKey d xs

def sortByDispKey : List ReviewDispInput → List ReviewDispInput
  | [] => []
  | d :: rest => insertSortedByDispKey d (sortByDispKey rest)

/-- Within one planned run, pick each `FindingID/TaskID` key's latest disposition
and sort lexicographically by `dispositionKey`, matching `latestDispositions`
(`internal/board/review_disposition.go:654-664`). -/
def selectLatestRunDisps (runRecords : List ReviewDispInput) : List ReviewDispInput :=
  sortByDispKey (runRecords.foldl (fun acc d => upsertLatestDispKey d acc) [])

/-- Across planned runs in traversal order, drop abandoned runs, apply
`selectLatestRunDisps` within each run boundary, and keep only `taskID`'s own
dispositions (`internal/board/residual_completion.go:91-146`). -/
def selectLatestCardDisps (taskID : String) (history : List ReviewDispInput) :
    List ReviewDispInput :=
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
      if hasReviewSnapshot c.items d.runID d.findingID then
        appendReviewDisps taskID groupID seq c rest
      else if ResidualLedger.counterWritable64 seq && ResidualLedger.counterWritable64 c.next then
        let it : LedgerItem := ⟨makeItemID taskID c.next, taskID, groupID,
          .review d.runID d.findingID d.recordID d.status, cat,
          d.original, d.basis, d.evidencePath, d.author, false, seq + 1⟩
        let c' := { c with next := c.next + 1, items := c.items ++ [it] }
        appendReviewDisps taskID groupID (seq + 1) c' rest
      else none

/-- Done-gate and review-residual snapshot step reusing `CompletionEvidence`.
Filters out abandoned runs, foreign cards, and superseded earlier dispositions
so only each `(runID, findingID)`'s latest non-abandoned disposition for
`taskID` is snapshotted with its exact immutable original fields. -/
def stageDoneResidualsStep (s : ProjectLedger) (taskID groupID : String)
    (startedValid activationValid beforeActivation : Bool)
    (disps : List ReviewDispInput) : Option ProjectLedger :=
  let gateApplies := ceAccepts "residualApplies"
    [startedValid, activationValid, beforeActivation]
  let gateOK :=
    if gateApplies then
      let found := (s.cards taskID).isSome
      let recd := match s.cards taskID with | some c => c.recorded | none => false
      ceAccepts "residualRecord" [found, recd]
    else true
  if !gateOK then none
  else
    let c := cardOrInit s taskID
    match appendReviewDisps taskID groupID s.seq c (selectLatestCardDisps taskID disps) with
    | none => none
    | some (seq', c') =>
      if c' == c then some s
      else
        let idx' := insertSortedUnique taskID s.taskIndex
        some { s with seq := seq', cards := updateMap s.cards taskID (some c'), taskIndex := idx' }

/-- One triage entry targeting item `(taskID, itemID)`. -/
structure TriageInput where
  taskID : String
  itemID : String
  state : Nat
  refTaskID : String   -- for duplicate, the owning card of `ref`
  ref : String
  reason : String
  labelValid : Bool
  deriving DecidableEq, Repr

/-- Validate a single triage input against the current project ledger using
`ResidualLedger.admitLiveItem` and `ResidualLedger.admitTriageRecord`. -/
def validateTriageInput (s : ProjectLedger) (e : TriageInput) : Bool :=
  let cardOpt := s.cards e.taskID
  let itemOpt := cardOpt.bind (fun c => findItemOnCard c e.itemID)
  let sup := match itemOpt with | some it => it.superseded | none => false
  let liveRes := ResidualLedger.runEvent 0 "admitLiveItem"
    [boolV true, boolV cardOpt.isSome, boolV itemOpt.isSome, boolV sup]
  if ResidualLedger.rejectionOf liveRes.1 != some 0 then false
  else
    let refEmpty := e.ref.isEmpty
    let refCardExists := (s.boardCards e.ref).isSome
    let refSelf := e.ref == e.itemID
    let refDupLive := isLiveItem s e.refTaskID e.ref
    let reasonNonblank := ReviewAdvanceEvidence.nonblank e.reason
    let recRes := ResidualLedger.runEvent 0 "admitTriageRecord"
      [enumV e.state, boolV refEmpty, boolV refCardExists, boolV refSelf,
       boolV refDupLive, boolV e.labelValid, boolV reasonNonblank]
    ResidualLedger.rejectionOf recRes.1 == some 0

def applyTriageList (authorKind : Nat) (author decision : String) :
    ProjectLedger → List (TriageInput × Option String) → ProjectLedger × List LedgerTriage
  | s, [] => (s, [])
  | s, (e, accFrom) :: rest =>
    let nextSeq := s.seq + 1
    let recID := "rec-" ++ toString nextSeq
    let r : LedgerTriage := ⟨recID, e.itemID, e.state, e.ref, e.reason, author,
      authorKind, decision, accFrom, nextSeq⟩
    let c := cardOrInit s e.taskID
    let c' := { c with triage := c.triage ++ [r] }
    let s1 := { s with seq := nextSeq, cards := updateMap s.cards e.taskID (some c') }
    let (sFinal, rs) := applyTriageList authorKind author decision s1 rest
    (sFinal, r :: rs)

/-- Atomic multi-item / multi-card triage batch (`TriageResiduals`). Refuses the
entire batch with zero writes if any entry fails or `seq` overflows. -/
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

/-- Resolve the ref-target owning task for a stored `duplicate` proposal via
a caller-supplied parser `refTaskOf` (matching `residualTaskOf` in Go). -/
def selectAcceptCandidates (s : ProjectLedger) (categories : List Nat)
    (taskFilter : Option String) (refTaskOf : String → String) (labelValid : String → Bool) :
    List (TriageInput × Option String) :=
  let tasks := match taskFilter with | some t => [t] | none => s.taskIndex
  tasks.flatMap fun tid =>
    match s.cards tid with
    | none => []
    | some c =>
      c.items.filterMap fun it =>
        let pend := itemProposalPending c it.itemID
        let selRes := ResidualLedger.runEvent 0 "selectAcceptItem"
          [boolV it.superseded, boolV (!categories.isEmpty),
           boolV (categories.contains it.category), boolV pend]
        if ResidualLedger.selectedOf selRes.1 == some true then
          match pendingProposalRec c it.itemID with
          | none => none
          | some prop =>
            some (⟨tid, it.itemID, prop.state, refTaskOf prop.ref, prop.ref,
                   prop.reason, labelValid prop.ref⟩, some prop.recordID)
        else none

/-- Atomic proposal acceptance (`AcceptResidualProposals`). Re-validates every
selected pending proposal against the current board and ledger; one stale
reference or `seq` overflow refuses the entire batch with zero writes. -/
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

/-- Project listing view driven by `ResidualLedger.selectListItem` and
`ResidualEffective.effStateOf`. -/
def listResidualsView (s : ProjectLedger) (fState fSource : Nat)
    (taskFilter groupFilter : Option String) (categories : List Nat)
    (includeDeferred : Bool) : List LedgerItem :=
  let tasks := match taskFilter with | some t => [t] | none => s.taskIndex
  tasks.flatMap fun tid =>
    match s.cards tid with
    | none => []
    | some c =>
      c.items.filter fun it =>
        let eff := itemEffectiveState c it.itemID
        let taskMatch := match taskFilter with | some t => it.taskID == t | none => true
        let groupMatch := match groupFilter with | some g => it.groupID == g | none => true
        let sourceMatch :=
          match fSource with
          | 0 => true
          | 1 => it.source.toKernel == 0
          | 2 => it.source.toKernel == 1
          | _ => false
        let selRes := ResidualLedger.runEvent 0 "selectListItem"
          [boolV it.superseded, boolV taskMatch, boolV groupMatch, boolV sourceMatch,
           boolV (!categories.isEmpty), boolV (categories.contains it.category),
           boolV (it.category == 6), boolV includeDeferred, boolV (categories.contains 6),
           enumV fState, enumV eff]
        ResidualLedger.selectedOf selRes.1 == some true

/-- `ReadResidual`: reads an item (including superseded ones) and its triage history. -/
def readResidualDetail (s : ProjectLedger) (taskID itemID : String) :
    Option (LedgerItem × List LedgerTriage) :=
  (s.cards taskID).bind fun c =>
    (findItemOnCard c itemID).map fun it =>
      (it, c.triage.filter fun r => r.itemID == itemID)

/-- Archive pruning of one control-group directory, guarded by
`ResidualLedger.pruneGroupEligible`. -/
def pruneGroupStep (s : ProjectLedger) (groupName : String) : ProjectLedger :=
  let eligible := (ResidualLedger.runEvent 0 "pruneGroupEligible"
    [boolV true, boolV (hasPrefix groupName reservedPrefix)]).2
  if eligible then
    { s with cards := fun _ => none, taskIndex := [] }
  else s

/-! ## Core multi-card ledger theorems -/

private theorem eq_some_getD {α : Type} {o : Option α} {d : α} (h : o.isSome = true) :
    o = some (o.getD d) := by
  cases o with
  | none => cases h
  | some v => rfl

/-- Write-once activation immutability: first open writes `newStamp`; any later
valid open preserves it unchanged; a damaged file refuses open without overwriting. -/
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
  refine ⟨{ s with activation := some st1 }, ?_, rfl, ?_, ?_, ?_⟩
  · simp [openActivationStep, hEmpty, h1]
  · simp [openActivationStep, h2]
  · simp [openActivationStep, h3]
  · simp [openActivationStep, h4]

/-- Under a wrap-up grant (`grant = true`), submitting `none = true` (`cats = []`)
never supersedes any existing item (neither `record` nor `review`), preserves
`seq` and `next`, and sets `recorded = true`. -/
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
    | cons it rest ih =>
      simp only [List.map_cons, ih]
      cases it.source <;> simp [ItemSource.toKernel, ResidualLedger.wrapUp_grant_never_supersedes]
  have hSt : ResidualLedger.rejectionOf
      (ResidualLedger.runEvent 0 "admitRecordState" [enumV col.toKernel]).1 = some 0 := by
    rcases hWorkingOrReview with rfl | rfl <;> decide
  have hSh : ResidualLedger.rejectionOf
      (ResidualLedger.runEvent 0 "admitRecordShape" [boolV true, boolV false, boolV false]).1 = some 0 := by
    decide
  have hCard : (ResidualLedger.runEvent 4294967295 "checkCardRecord"
      [boolV true, boolV ((cardOrInit s taskID).taskID == taskID),
       natV (hi32 (cardOrInit s taskID).next), natV (lo32 (cardOrInit s taskID).next)]).2 = true := by
    have h := ResidualLedger.checkCardRecord_spec true true (cardOrInit s taskID).next hCardValid.2.2
    simpa [hi32, lo32, hCardValid.1, hCardValid.2.1] using h
  let c := cardOrInit s taskID
  let c' : CardLedger := { c with recorded := true }
  let s' : ProjectLedger := { s with
    cards := updateMap s.cards taskID (some c')
    taskIndex := insertSortedUnique taskID s.taskIndex }
  refine ⟨s', c'.items.filter (fun it => !it.superseded), ?_, rfl, ?_, ?_, ?_⟩
  · unfold recordResidualsStep
    simp only [hCol, hSt, hSh, hCard, counterRoomSteps, hApply, buildRecordItems,
      List.isEmpty_nil, List.length_nil, Nat.not_lt_zero, decide_false,
      List.all_nil, List.append_nil, Nat.add_zero, bne_self_eq_false,
      Bool.false_eq_true, Bool.not_true, ↓reduceIte]
    rfl
  · simp [s', c', updateMap]
  · simp [s', c', c, updateMap]
  · simp [s', c', c, updateMap]

/-- Outside a wrap-up grant (`grant = false`), `applySupersede` marks every
`record` item `superseded = true` while keeping every `review` and legacy `other`
item completely unchanged (including immutable `recordID`, `dispStatus`, `text`,
`reason`, `evidence`, `recordedBy`) and preserving every item in the list for
`readResidualDetail`. -/
theorem applySupersede_replace_preserves_review_and_history (items : List LedgerItem) :
    (applySupersede false items).length = items.length ∧
    (∀ it ∈ applySupersede false items,
      match it.source with
      | .record => it.superseded = true
      | .review _ _ _ _ => ∃ orig ∈ items, orig = it
      | .other _ => ∃ orig ∈ items, orig = it) := by
  induction items with
  | nil => simp [applySupersede]
  | cons it rest ih =>
    constructor
    · simp [applySupersede]
    · intro x hx
      simp only [applySupersede, List.map_cons, List.mem_cons] at hx
      rcases hx with rfl | hrest
      · cases hsrc : it.source with
        | record =>
          have hs : ResidualLedger.supersedeOf
              (ResidualLedger.runEvent 0 "supersedeOnRecord" [boolV false, enumV 0]).1 = some true := by
            decide
          simp [ItemSource.toKernel, hs]
        | review r f rid st =>
          have hs : ResidualLedger.supersedeOf
              (ResidualLedger.runEvent 0 "supersedeOnRecord" [boolV false, enumV 1]).1 = some false := by
            decide
          simp [ItemSource.toKernel, hsrc, hs]
        | other k =>
          have hs : ResidualLedger.supersedeOf
              (ResidualLedger.runEvent 0 "supersedeOnRecord" [boolV false, enumV 2]).1 = some false := by
            decide
          simp [ItemSource.toKernel, hsrc, hs]
      · have h := ih.2 x hrest
        cases hxsrc : x.source with
        | record => simpa [hxsrc] using h
        | review r f rid st =>
          rw [hxsrc] at h
          obtain ⟨orig, horig, rfl⟩ := h
          exact ⟨orig, List.mem_cons_of_mem _ horig, rfl⟩
        | other k =>
          rw [hxsrc] at h
          obtain ⟨orig, horig, rfl⟩ := h
          exact ⟨orig, List.mem_cons_of_mem _ horig, rfl⟩

/-- `uint64` counter overflow refusal on `Seq` in `recordResidualsStep`. -/
theorem record_seq_overflow_refused (s : ProjectLedger) (taskID groupID : String)
    (grant noneFlag : Bool) (cats : List Nat)
    (hRange : s.seq < uint64Limit) (hOver : uint64Limit ≤ s.seq + cats.length) :
    recordResidualsStep s taskID groupID grant noneFlag cats = none := by
  have hRoom : counterRoomSteps s.seq cats.length = false := by
    rw [counterRoomSteps_iff s.seq cats.length hRange]
    exact decide_eq_false (by omega)
  unfold recordResidualsStep
  cases s.boardCards taskID with
  | none => rfl
  | some col =>
    simp [hRoom]

/-- `uint64` counter overflow refusal on `Next` in `recordResidualsStep`. -/
theorem record_next_overflow_refused (s : ProjectLedger) (taskID groupID : String)
    (grant noneFlag : Bool) (cats : List Nat)
    (hRange : (cardOrInit s taskID).next < uint64Limit)
    (hOver : uint64Limit ≤ (cardOrInit s taskID).next + cats.length) :
    recordResidualsStep s taskID groupID grant noneFlag cats = none := by
  have hRoom : counterRoomSteps (cardOrInit s taskID).next cats.length = false := by
    rw [counterRoomSteps_iff (cardOrInit s taskID).next cats.length hRange]
    exact decide_eq_false (by omega)
  unfold recordResidualsStep
  cases s.boardCards taskID with
  | none => rfl
  | some col =>
    simp [hRoom]

/-- Record item batch limit (`> 200`) is refused. -/
theorem record_batch_limit_refused (s : ProjectLedger) (taskID groupID : String)
    (grant : Bool) (cats : List Nat) (hOver : maxItems < cats.length) :
    recordResidualsStep s taskID groupID grant false cats = none := by
  have hNonempty : (!cats.isEmpty) = true := by
    cases cats with
    | nil => simp [maxItems] at hOver
    | cons _ _ => rfl
  have hGt : decide (cats.length > maxItems) = true := decide_eq_true hOver
  have hSh : ResidualLedger.rejectionOf
      (ResidualLedger.runEvent 0 "admitRecordShape" [boolV false, boolV true, boolV true]).1 = some 4 := by
    decide
  unfold recordResidualsStep
  cases s.boardCards taskID with
  | none => rfl
  | some col =>
    simp [hNonempty, hGt, hSh]

/-- Triage batch limit (`> 500`) is refused with zero writes. -/
theorem triage_batch_limit_refused (s : ProjectLedger) (authorKind : Nat)
    (author decision : String) (ap dv dnb : Bool) (entries : List TriageInput)
    (hOver : maxTriage < entries.length) :
    triageBatchStep s authorKind author decision ap dv dnb entries = none := by
  have hNotEmpty : entries.isEmpty = false := by
    cases entries with
    | nil => simp [maxTriage] at hOver
    | cons _ _ => rfl
  have hGt : decide (entries.length > maxTriage) = true := decide_eq_true hOver
  have hB : ResidualLedger.rejectionOf
      (ResidualLedger.runEvent 0 "admitTriageBatch" [boolV false, boolV true]).1 = some 11 := by
    decide
  unfold triageBatchStep
  simp [hNotEmpty, hGt, hB]

/-- Triage `uint64` sequence overflow is refused with zero writes. -/
theorem triage_seq_overflow_refused (s : ProjectLedger) (authorKind : Nat)
    (author decision : String) (ap dv dnb : Bool) (entries : List TriageInput)
    (hRange : s.seq < uint64Limit) (hOver : uint64Limit ≤ s.seq + entries.length) :
    triageBatchStep s authorKind author decision ap dv dnb entries = none := by
  have hRoom : counterRoomSteps s.seq entries.length = false := by
    rw [counterRoomSteps_iff s.seq entries.length hRange]
    exact decide_eq_false (by omega)
  unfold triageBatchStep
  simp [hRoom]

/-- Atomic all-or-nothing triage batch: if ANY single entry in `entries` fails
validation, `triageBatchStep` returns `none` (zero writes to any card or `seq`). -/
theorem triage_batch_atomic_on_bad_entry (s : ProjectLedger) (authorKind : Nat)
    (author decision : String) (ap dv dnb : Bool) (entries : List TriageInput)
    (bad : TriageInput) (hMem : bad ∈ entries) (hBad : validateTriageInput s bad = false) :
    triageBatchStep s authorKind author decision ap dv dnb entries = none := by
  have hAll : entries.all (validateTriageInput s) = false := by
    apply Bool.eq_false_iff.mpr
    intro h
    have := List.all_eq_true.mp h bad hMem
    rw [hBad] at this
    contradiction
  unfold triageBatchStep
  simp [hAll]

/-- Done gate reuses `CompletionEvidence`: when `started >= activated`
(`startedValid = true`, `activationValid = true`, `beforeActivation = false`)
and the card has no completion record (`recorded = false`), `stageDoneResidualsStep`
refuses (`none`). -/
theorem done_gate_requires_record_when_active (s : ProjectLedger) (taskID groupID : String)
    (disps : List ReviewDispInput)
    (hUnrec : match s.cards taskID with | some c => c.recorded = false | none => True) :
    stageDoneResidualsStep s taskID groupID true true false disps = none := by
  have hApp : ceAccepts "residualApplies" [true, true, false] = true := by decide
  unfold stageDoneResidualsStep
  rw [hApp]
  cases hc : s.cards taskID with
  | none =>
    have hR : ceAccepts "residualRecord" [false, false] = false := by decide
    simp [hR]
  | some c =>
    rw [hc] at hUnrec
    have hR : ceAccepts "residualRecord" [true, false] = false := by decide
    simp [hUnrec, hR]

/-- Review-disposition snapshot deduplication reuses `CompletionEvidence.sameResidual`:
if every disposition in `disps` already has a review snapshot in `c.items`,
`appendReviewDisps` appends zero items and leaves `seq` and `c` unchanged. -/
theorem snapshot_dedup_reuses_completion_evidence (taskID groupID : String) (seq : Nat)
    (c : CardLedger) (disps : List ReviewDispInput)
    (hPresent : ∀ d ∈ disps, reviewCategoryOf d ≠ none → hasReviewSnapshot c.items d.runID d.findingID = true) :
    appendReviewDisps taskID groupID seq c disps = some (seq, c) := by
  induction disps with
  | nil => rfl
  | cons d rest ih =>
    unfold appendReviewDisps
    cases hcat : reviewCategoryOf d with
    | none =>
      exact ih (fun x hx hne => hPresent x (List.mem_cons_of_mem _ hx) hne)
    | some cat =>
      have hDup : hasReviewSnapshot c.items d.runID d.findingID = true :=
        hPresent d List.mem_cons_self (by simp [hcat])
      simp only [hDup, ↓reduceIte]
      exact ih (fun x hx hne => hPresent x (List.mem_cons_of_mem _ hx) hne)

private theorem upsertLatestDispKey_mem {d x : ReviewDispInput} {acc : List ReviewDispInput}
    (hx : x ∈ upsertLatestDispKey d acc) : x = d ∨ x ∈ acc := by
  induction acc with
  | nil => simp only [upsertLatestDispKey, List.mem_singleton] at hx; exact Or.inl hx
  | cons y ys ih =>
    unfold upsertLatestDispKey at hx; split at hx
    · rcases List.mem_cons.mp hx with rfl | hy
      · exact Or.inl rfl
      · exact Or.inr (List.mem_cons_of_mem _ hy)
    · rcases List.mem_cons.mp hx with rfl | hy
      · exact Or.inr List.mem_cons_self
      · exact (ih hy).elim Or.inl (fun h => Or.inr (List.mem_cons_of_mem _ h))

private theorem insertSortedByDispKey_mem {d x : ReviewDispInput} {ys : List ReviewDispInput}
    (hx : x ∈ insertSortedByDispKey d ys) : x = d ∨ x ∈ ys := by
  induction ys with
  | nil => simp only [insertSortedByDispKey, List.mem_singleton] at hx; exact Or.inl hx
  | cons y yt ih =>
    unfold insertSortedByDispKey at hx; split at hx
    · exact List.mem_cons.mp hx
    · rcases List.mem_cons.mp hx with rfl | hy
      · exact Or.inr List.mem_cons_self
      · exact (ih hy).elim Or.inl (fun h => Or.inr (List.mem_cons_of_mem _ h))

private theorem sortByDispKey_mem {x : ReviewDispInput} {xs : List ReviewDispInput}
    (hx : x ∈ sortByDispKey xs) : x ∈ xs := by
  induction xs with
  | nil => cases hx
  | cons d rest ih =>
    exact (insertSortedByDispKey_mem hx).elim (fun h => h ▸ List.mem_cons_self)
      (fun h => List.mem_cons_of_mem _ (ih h))

private theorem foldl_upsert_all {P : ReviewDispInput → Prop} (xs acc : List ReviewDispInput)
    (hAcc : ∀ x ∈ acc, P x) (hXs : ∀ x ∈ xs, P x) :
    ∀ x ∈ xs.foldl (fun a d => upsertLatestDispKey d a) acc, P x := by
  induction xs generalizing acc with
  | nil => exact hAcc
  | cons d rest ih =>
    exact ih _ (fun x hx => (upsertLatestDispKey_mem hx).elim (fun h => h ▸ hXs d List.mem_cons_self) (hAcc x))
      (fun x hx => hXs x (List.mem_cons_of_mem _ hx))

theorem selectLatestCardDisps_only_own_nonabandoned (taskID : String) (history : List ReviewDispInput) :
    ∀ d ∈ selectLatestCardDisps taskID history,
      d.abandoned = false ∧ d.taskID = taskID ∧ d ∈ history := by
  intro d hd
  unfold selectLatestCardDisps at hd
  rw [List.mem_flatMap] at hd
  rcases hd with ⟨r, _, hdr⟩
  rw [List.mem_filter] at hdr
  rcases hdr with ⟨hSel, hTid⟩
  have hFold := sortByDispKey_mem hSel
  have hInLive : d ∈ (history.filter fun x => !x.abandoned).filter fun x => x.runID == r :=
    foldl_upsert_all _ [] (fun _ h => by cases h) (fun _ h => h) d hFold
  rw [List.mem_filter] at hInLive
  rw [List.mem_filter] at hInLive
  exact ⟨by simpa using hInLive.1.2, beq_iff_eq.mp hTid, hInLive.1.1⟩

/-- Every newly appended review snapshot item preserves the exact immutable
identity and original payload (`recordID`, `status`, `original`, `basis`,
`evidencePath`, `author`) of one disposition in `disps`. -/
theorem appendReviewDisps_preserves_original_fields (taskID groupID : String) (seq seq' : Nat)
    (c c' : CardLedger) (disps : List ReviewDispInput)
    (hApp : appendReviewDisps taskID groupID seq c disps = some (seq', c')) :
    ∀ it ∈ c'.items, it ∈ c.items ∨
      ∃ d ∈ disps, ∃ cat, reviewCategoryOf d = some cat ∧
        it.source = .review d.runID d.findingID d.recordID d.status ∧
        it.category = cat ∧
        it.text = d.original ∧
        it.reason = d.basis ∧
        it.evidence = d.evidencePath ∧
        it.recordedBy = d.author ∧
        it.superseded = false := by
  induction disps generalizing seq c with
  | nil =>
    simp only [appendReviewDisps, Option.some.injEq, Prod.mk.injEq] at hApp
    rcases hApp with ⟨_, rfl⟩
    intro it hit; exact Or.inl hit
  | cons d rest ih =>
    unfold appendReviewDisps at hApp
    cases hcat : reviewCategoryOf d with
    | none =>
      rw [hcat] at hApp
      intro it hit
      rcases ih seq c hApp it hit with hOld | ⟨d', hd', cat', hrest⟩
      · exact Or.inl hOld
      · exact Or.inr ⟨d', List.mem_cons_of_mem _ hd', cat', hrest⟩
    | some cat =>
      rw [hcat] at hApp
      by_cases hDup : hasReviewSnapshot c.items d.runID d.findingID = true
      · simp only [hDup, ↓reduceIte] at hApp
        intro it hit
        rcases ih seq c hApp it hit with hOld | ⟨d', hd', cat', hrest⟩
        · exact Or.inl hOld
        · exact Or.inr ⟨d', List.mem_cons_of_mem _ hd', cat', hrest⟩
      · simp only [hDup, Bool.false_eq_true, ↓reduceIte] at hApp
        by_cases hRoom : (ResidualLedger.counterWritable64 seq && ResidualLedger.counterWritable64 c.next) = true
        · simp only [hRoom, ↓reduceIte] at hApp
          let newIt : LedgerItem := ⟨makeItemID taskID c.next, taskID, groupID,
            .review d.runID d.findingID d.recordID d.status, cat,
            d.original, d.basis, d.evidencePath, d.author, false, seq + 1⟩
          intro it hit
          rcases ih (seq + 1) { c with next := c.next + 1, items := c.items ++ [newIt] } hApp it hit with hIn | ⟨d', hd', cat', hrest⟩
          · rw [List.mem_append, List.mem_singleton] at hIn
            rcases hIn with hOld | rfl
            · exact Or.inl hOld
            · exact Or.inr ⟨d, List.mem_cons_self, cat, hcat, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
          · exact Or.inr ⟨d', List.mem_cons_of_mem _ hd', cat', hrest⟩
        · rw [ite_eq_right_iff.mpr (fun h => absurd h hRoom)] at hApp
          cases hApp

/-- Every review snapshot written by `stageDoneResidualsStep` comes strictly from
a non-abandoned own-card latest disposition and preserves its exact immutable
`recordID`, `status`, `original`, `basis`, `evidencePath`, and `author`. -/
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
  unfold stageDoneResidualsStep at hStep
  dsimp only at hStep
  by_cases hGate :
      (!(if ceAccepts "residualApplies" [sv, av, ba] = true then
          ceAccepts "residualRecord" [(s.cards taskID).isSome,
            match s.cards taskID with | some c => c.recorded | none => false]
        else true)) = true
  · rw [ite_eq_left_iff.mpr (fun h => absurd hGate h)] at hStep
    cases hStep
  · rw [ite_eq_right_iff.mpr (fun h => absurd h hGate)] at hStep
    cases hApp : appendReviewDisps taskID groupID s.seq (cardOrInit s taskID) (selectLatestCardDisps taskID disps) with
    | none => rw [hApp] at hStep; cases hStep
    | some pair =>
      rcases pair with ⟨seq', c'⟩
      rw [hApp] at hStep
      dsimp only at hStep
      by_cases hSame : (c' == cardOrInit s taskID) = true
      · rw [ite_eq_left_iff.mpr (fun h => absurd hSame h)] at hStep
        injection hStep with hEq; subst hEq
        intro it hit; exact Or.inl hit
      · rw [ite_eq_right_iff.mpr (fun h => absurd h hSame)] at hStep
        injection hStep with hEq; subst hEq
        intro it hit
        have hCard : cardOrInit { s with seq := seq', cards := updateMap s.cards taskID (some c'), taskIndex := insertSortedUnique taskID s.taskIndex } taskID = c' := by
          simp [cardOrInit, updateMap]
        rw [hCard] at hit
        rcases appendReviewDisps_preserves_original_fields taskID groupID s.seq seq'
          (cardOrInit s taskID) c' (selectLatestCardDisps taskID disps) hApp it hit with hOld | ⟨d, hd, cat, hfields⟩
        · exact Or.inl hOld
        · have hOwn := selectLatestCardDisps_only_own_nonabandoned taskID disps d hd
          exact Or.inr ⟨d, hd, cat, hOwn.1, hOwn.2.1, hOwn.2.2, hfields⟩

/-- `00000000-residual-group` is exempt from archive pruning: running
`pruneGroupStep` on `residualControlGroup` leaves the entire ledger intact. -/
theorem prune_preserves_residual_ledger (s : ProjectLedger) :
    pruneGroupStep s residualControlGroup = s := by
  have hPre : hasPrefix residualControlGroup reservedPrefix = true := by decide
  have hElig : (ResidualLedger.runEvent 0 "pruneGroupEligible" [boolV true, boolV true]).2 = false := by
    decide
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
