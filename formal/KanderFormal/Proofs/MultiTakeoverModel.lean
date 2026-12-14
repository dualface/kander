import KanderFormal.Proofs.ReviewSpecDocument
import KanderFormal.Proofs.CardManagementSteps
import KanderFormal.Proofs.CoordinatorMember
import KanderFormal.Proofs.ServerClaim
import KanderFormal.Proofs.ServerGroupLease
import KanderFormal.Proofs.ServerIntegration
import KanderFormal.Proofs.ServerDelivery
import KanderFormal.Proofs.MemberDelivery
import KanderFormal.Proofs.CompletionEvidence
import KanderFormal.Proofs.CardLifecycle
import KanderFormal.Proofs.Dispatch
import KanderFormal.Proofs.RosterAssembly
import KanderFormal.Proofs.WorkflowProgress

/-! Generalized multi-takeover workflow model for arbitrary finite rosters and
arbitrary finite interleaved authority handoffs across:
- card holder claims (`ServerClaim`),
- group coordinator leases (`ServerGroupLease`),
- target integration leases (`ServerIntegration`), and
- arbitrary finite concurrent/sequential in-flight Git CAS pushes.

Directly composes all nine production Lean machine step functions (`ServerClaim`,
`ServerGroupLease`, `ServerIntegration`, `ServerDelivery`, `MemberDelivery`,
`CompletionEvidence`, `CardLifecycle`, `Dispatch`, and `RosterAssembly`) using
runtime member/record fields without hardcoding roster sizes or closed constants. -/
namespace KanderFormal.Proofs.MultiTakeoverModel

open KanderFormal Machines WorkflowProgress WorkflowRecords

/-- Finite counter bounds matching the `uint64`/`uint32` headroom parameters of
the production state machines. Progress requires finite remaining room; safety
and refusals hold at every bound, including when headroom is exhausted. -/
structure MultiBounds where
  maxClaimGen : Nat
  maxCoordGen : Nat
  maxTargetGen : Nat
  maxTargetRev : Nat
  maxDeliveryRev : Nat
  maxRound : Nat
  maxEpoch : Nat
  deriving DecidableEq, Repr

def MultiBounds.claimParams (b : MultiBounds) : Params := fun _ => b.maxClaimGen
def MultiBounds.coordParams (b : MultiBounds) : Params := fun _ => b.maxCoordGen
def MultiBounds.targetParams (b : MultiBounds) : Params :=
  fun k => if k == "maxGen" then b.maxTargetGen
    else if k == "maxRev" then b.maxTargetRev else b.maxCoordGen
def MultiBounds.deliveryParams (b : MultiBounds) : Params :=
  fun k => if k == "maxGen" then b.maxClaimGen else b.maxDeliveryRev
def MultiBounds.dispatchParams (b : MultiBounds) : Params :=
  fun k => if k == "maxRound" then b.maxRound else b.maxEpoch
def MultiBounds.cardParams : Params := fun _ => 1

/-- Check a stateless event on `CompletionEvidence`. -/
def completionAccepts (name : String) (args : List Val) : Bool :=
  (run CompletionEvidence.completionEvidenceMachine (fun _ => 0)
    (initial CompletionEvidence.completionEvidenceMachine (fun _ => 0))
    ⟨name, args⟩).2

/-- Check a stateless boolean event on `MemberDelivery`. -/
def memberAccepts (name : String) (facts : List Bool) : Bool :=
  (MemberDelivery.runFacts name facts).2

/-- Map `WorkflowRecords.Result` onto `CompletionEvidence.moveResult` enum indices. -/
def resultCode : WorkflowRecords.Result → Nat
  | .completed => 1
  | .cancelled => 3
  | .duplicate => 4
  | .wontfix => 5

/-- Parsed Git fields persisted with the task document. The empty target
selects the mainline, as in IntegrationTargetOf. -/
structure TaskGit where
  branch : String := ""
  target : String := ""
  deriving DecidableEq

def validTargetSegment (s : List Char) : Bool :=
  let ascii := fun c : Char => c.isAlpha || c.isDigit
  s.head?.any ascii && s.all (fun c => ascii c || ['.', '_', '-'].contains c) &&
    !(".lock".toList.isSuffixOf s) && s.getLast? != some '.' &&
    !(s.zip s.tail).contains ('.', '.')

/-- IntegrationTargetOf accepts an omitted target and otherwise validates
the complete branch, including each slash-separated component. -/
def validTarget (s : String) : Bool :=
  let chars := s.toList
  s.isEmpty || (chars.length ≤ 100 && s != "HEAD" &&
    !("refs/".toList.isPrefixOf chars) && !("group/".toList.isPrefixOf chars) &&
    (chars.splitOn '/').all validTargetSegment)

def TaskGit.valid (spec : TaskGit) : Bool :=
  !spec.branch.isEmpty && validTarget spec.target

def validOID (s : String) : Bool :=
  s.length == 40 && s.toList.all fun ch => ch.isDigit || ('a' ≤ ch && ch ≤ 'f')

/-- A Git integration source supplied with verified wrap-up evidence.
The same object is the dispatch base and completion delivery. -/
abbrev WrapSource := { s : String // validOID s = true }

/-- Immutable input of a wrap-up dispatch, with its completion receipt. -/
structure DispatchRecord where
  task : Nat
  generation : Nat
  integration : Nat
  target : String
  round : Nat
  epoch : Nat
  base : String
  source : String
  completed : Option (String × Nat) := none

/-- One slot in an arbitrary finite ordered group roster. `inGroup` mirrors
`card.TaskGroup != ""` (`internal/board/prune.go:589`); group multi-takeover
slots carry `inGroup = true` while `inGroup = false` fails `retainWithdrawal`. -/
structure MemberSlot where
  taskID : Nat
  goal : Goal
  inGroup : Bool := true
  card : CardLifecycle.Card
  claim : ServerClaim.Cl
  delivery : ServerDelivery.Dl
  cardRev : Nat
  cycleBound : Bool
  dispatch : Dispatch.Dp
  receiptGen : Option Nat
  receiptMemberGen : Option Nat
  archivedRecord : Option ArchiveRecord
  doneResult : Option Result
  git : TaskGit := {}
  dispatchRecord : Option DispatchRecord := none
  storedSpec : Option StoredSpec := none
  crlf : Bool := false

def MemberSlot.specDigest (m : MemberSlot) := m.storedSpec.map StoredSpec.digest

/-- HTTP has parsed the header and calculated the digest of the received
bytes. Only the two Git fields are editable in this projection of spec.md. -/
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
  round : Nat := 0
  epoch : Nat := 0
  decision : String := ""
  deriving DecidableEq

def SpecEdit.approved (q : SpecEdit) := ReviewAdvanceEvidence.nonblank q.decision

def SpecEdit.scopedKey (q : SpecEdit) : ScopedKey :=
  (q.key,q.scope,q.holderTask,q.tokenGen,q.proofs,q.taskID,q.path)

def SpecEdit.change (q : SpecEdit) (m : MemberSlot) : Nat :=
  if q.git.target == m.git.target then 0 else 2

def SpecEdit.baseDigest (q : SpecEdit) (m : MemberSlot) :=
  (q.body.map (·.normalized m.crlf)).getD q.received

def SpecEdit.snapshot (q : SpecEdit) (m : MemberSlot) : StoredSpec :=
  ⟨q.baseDigest m, if CardLifecycle.records m.card (q.change m) q.approved then
    some ⟨m.cardRev + 1, q.decision, m.git.target, q.git.target⟩ else none⟩

def SpecEdit.committedDigest (q : SpecEdit) (m : MemberSlot) := (q.snapshot m).digest

def SpecEdit.apply (q : SpecEdit) (m : MemberSlot) : MemberSlot :=
  { m with
    card := {m.card with dec :=
      if (q.snapshot m).appended.isSome then m.card.dec + 1 else m.card.dec}
    git := q.git
    cardRev := m.cardRev + 1
    storedSpec := some (q.snapshot m) }

/-- The projected body is a Lean String with a single parsed header.
The final card-management gate receives the actual column and the same
request facts as the board transaction. -/
def SpecEdit.commitGate (q : SpecEdit) (m : MemberSlot) : Bool :=
  let state := CardManagement.enc ⟨true, m.card.col, false, 0, 0, m.card.dec⟩
  let spec := q.path == "spec.md"
  (step CardManagement.M MultiBounds.cardParams state
    ⟨"putDocument", [boolV spec, boolV (q.digest == q.received), boolV true,
      boolV (q.expected == m.cardRev), boolV (m.claim.held && q.holderTask == m.taskID),
      boolV (!m.dispatch.bound), boolV spec, enumV 0, boolV q.approved,
      boolV (validTarget q.git.target)]⟩).isSome

/-- Compare-and-swap an unbound review document. A target change edits
the frozen contract. A branch-only change leaves that contract intact. -/
def SpecEdit.authorized (q : SpecEdit) (b : MultiBounds) (m : MemberSlot) : Prop :=
  q.taskID = m.taskID ∧ q.expected = m.cardRev ∧ q.path = "spec.md" ∧ q.digest = q.received ∧
  validTarget q.git.target = true ∧ m.dispatch.bound = false ∧ m.delivery.rrev ≤ m.cardRev ∧
  step ServerClaim.M b.claimParams (ServerClaim.enc m.claim)
    ⟨"write", [natV q.generation, natV q.tokenGen, boolV false]⟩ = some (ServerClaim.enc m.claim) ∧
  step Dispatch.M b.dispatchParams (Dispatch.enc m.dispatch)
    ⟨"exec", [natV q.round, natV q.epoch, boolV false, boolV false, boolV true]⟩ =
      some (Dispatch.enc m.dispatch) ∧
  step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc m.card)
    ⟨"update", [enumV (q.change m), boolV q.approved]⟩ = some (CardLifecycle.enc (q.apply m).card) ∧
  m.cardRev < 18446744073709551615 ∧ q.commitGate m = true ∧
  (q.body.map BoardText.original).getD q.received = q.received

instance (q : SpecEdit) (b : MultiBounds) (m : MemberSlot) : Decidable (q.authorized b m) := by
  unfold SpecEdit.authorized
  infer_instance

def preparedDispatch (m : MemberSlot) (rg : Nat) (d : Dispatch.Dp) (source : WrapSource) : DispatchRecord :=
  ⟨m.taskID, m.claim.gen, rg, m.git.target, d.round, d.epoch, source.val, source.val, none⟩

def DispatchRecord.matchesMember (r : DispatchRecord) (m : MemberSlot) : Bool :=
  r.task == m.taskID && r.generation == m.claim.gen && m.receiptGen == some r.integration &&
  m.receiptMemberGen == some r.generation && r.target == m.git.target &&
  r.round == m.dispatch.round && r.epoch == m.dispatch.epoch &&
  r.base == r.source && validOID r.source

def completedDispatch (m : MemberSlot) (col : Nat) : Option DispatchRecord := do
  let r ← m.dispatchRecord
  guard (r.matchesMember m)
  pure { r with completed := some (r.source, col) }

/-- Settled rounds are no longer authorized. The chain walker still
carries a completed receipt into the mirror for this task and claim cycle. -/
def settledDelivery (m : MemberSlot) : Option String := do
  guard (!m.dispatch.bound && m.dispatch.settled && m.dispatch.rcmp && m.dispatch.ph == 4)
  let r ← m.dispatchRecord
  guard (r.matchesMember m)
  let (commit, col) ← r.completed
  guard (commit == r.source && col == 4 && m.card.col == col)
  pure commit

def initSlot (taskID : Nat) (goal : Goal) : MemberSlot where
  taskID := taskID
  goal := goal
  inGroup := true
  card := ⟨0, false, 0, false⟩
  claim := ⟨false, 0, 0, false⟩
  delivery := ⟨0, 0, 0, 0, false⟩
  cardRev := 1
  cycleBound := false
  dispatch := ⟨0, 0, false, 0, 0, false, false, false, false, false⟩
  receiptGen := none
  receiptMemberGen := none
  archivedRecord := none
  doneResult := none

def initSlots (gs : List Goal) (startID : Nat := 1) : List MemberSlot :=
  (gs.zipIdx startID).map fun (g, id) => initSlot id g

/-- One protocol-8 paged upload chunk carrying canonical `(VersionedMember, Goal)` entries. -/
abbrev MultiUploadPage := RosterAssembly.Page (RosterAssembly.VersionedMember × Goal)

def uploadPageMembers (ps : List MultiUploadPage) : List RosterAssembly.VersionedMember :=
  ps.flatMap fun p => p.members.map Prod.fst

def uploadPageGoals (ps : List MultiUploadPage) : List Goal :=
  ps.flatMap fun p => p.members.map Prod.snd

def uploadOrdered (ps : List MultiUploadPage) : Prop :=
  ((uploadPageMembers ps).map (·.id)).Pairwise (· < ·)

/-- In-progress protocol-8 paged roster upload bound to a coordinator generation. -/
structure UploadSession where
  stored : List MultiUploadPage
  remaining : List MultiUploadPage
  fresh : Bool
  coordGen : Nat

/-- One submitted in-flight Git CAS push attempt carrying owner generation,
authority generation, expected base ref OID, target ref OID, and the ordered
`(taskID, claim.gen)` contributor roster baked into the pushed commit. -/
structure InFlightAttempt where
  execGen : Nat
  authGen : Nat
  expectedRef : Nat
  targetRef : Nat
  roster : List (Nat × Nat)
  settled : Bool
  deriving DecidableEq, Repr

/-- Remote target ref state: current ref OID (`0` = base, `k` = `k`-th CAS
advance), reviewed indicator, total successful Git CAS advances, the execution
generation of the latest landed push, the cumulative Git ancestry contributor
history (`landedRoster`, appended monotonically on every CAS advance), and the
latest pushed commit's contributor roster (`lastRoster`). -/
structure RemoteTarget where
  ref : Nat
  reviewed : Bool
  advances : Nat
  landedExecGen : Option Nat := none
  landedRoster : List (Nat × Nat) := []
  lastRoster : List (Nat × Nat) := []
  deriving DecidableEq, Repr

/-- Immutable committed execution record written under `integrations/<id>/executions/<gen>`. -/
structure CommittedExec where
  record : ServerIntegration.It
  memberGens : Nat → Option Nat

inductive ReviewStage | intake | reviewed deriving DecidableEq, Repr

structure MemberReport where
  commit : String := ""
  dispatch : Nat := 0
  epoch : Nat := 0
  base : String := ""
  deriving BEq

/-- Reconciliation history is independent of transient service availability. -/
structure GroupMirror where
  entries : Nat → CoordinatorMember.Mb := fun _ => ⟨0, 0, 0, 0, false, false⟩
  version : Nat := 0
  epoch : Nat := 0
  removals : Nat := 0
  request : List (Nat × Nat × MemberReport) := []
  deliveries : Nat → Option (Nat × String) := fun _ => none

structure MultiState where
  bounds : MultiBounds
  members : List MemberSlot
  review : ReviewStage
  coord : ServerGroupLease.Gl
  upload : Option UploadSession
  target : ServerIntegration.It
  reservedRef : Nat
  reservedMembers : Nat → Option Nat
  committedExecs : Nat → Option CommittedExec
  inFlightPushes : List InFlightAttempt
  remote : RemoteTarget
  mirror : GroupMirror := {}
  specReceipts : List (SpecEdit × MemberSlot) := []

def specAt (s : MultiState) (k : ScopedKey) :=
  s.specReceipts.find? fun r => r.1.scopedKey == k

def freeReceipt (s : MultiState) (k : ScopedKey) : Bool :=
  k.1 != 0 && (specAt s k).isNone

def initialState (bounds : MultiBounds) (gs : List Goal) (startID : Nat := 1) : MultiState where
  bounds := bounds
  members := initSlots gs startID
  review := .intake
  coord := ⟨0, 0, false⟩
  upload := none
  target := ⟨0, 0, 0, false, 0, 0, false, 0, false⟩
  reservedRef := 0
  reservedMembers := fun _ => none
  committedExecs := fun _ => none
  inFlightPushes := []
  remote := ⟨0, false, 0, none, [], []⟩

def goals (s : MultiState) : List Goal := s.members.map (·.goal)

def slotVersion (m : MemberSlot) : RosterAssembly.VersionedMember :=
  ⟨m.taskID, m.cardRev, m.claim.gen⟩

def currentVersions (s : MultiState) : List RosterAssembly.VersionedMember :=
  s.members.map slotVersion

/-- Runtime standing predicate evaluated from card/claim/delivery/archive fields
and `MemberDelivery` (`contributorStanding`, `publication`), never reading the
static `goal` label and without duplicating `contributorStanding`'s `col == 3`
or `claim.st == 2` checks outside the kernel call. -/
def standingReviewSlot (m : MemberSlot) : Bool :=
  !m.card.exc && m.claim.held && m.archivedRecord.isNone &&
  memberAccepts "contributorStanding" [m.card.col == 3, m.claim.st == 2] &&
  memberAccepts "publication"
    [m.delivery.pur != 0, m.delivery.pur == 2, m.delivery.rrev == m.cardRev,
     m.delivery.rgen == m.claim.gen, m.cycleBound]

/-- Standing member delivery snapshot projected into a reserved target roster.
Reads only runtime card/claim/delivery state via `standingReviewSlot`. -/
def rosterMemberMap (members : List MemberSlot) : Nat → Option Nat :=
  fun tid =>
    match members.find? (fun m => m.taskID == tid) with
    | some m => if standingReviewSlot m then some m.claim.gen else none
    | none => none

/-- Ordered `(taskID, claim.gen)` snapshot of live standing review contributors
carried by a push attempt and recorded on `RemoteTarget.landedRoster`. -/
def rosterPairs (members : List MemberSlot) : List (Nat × Nat) :=
  members.filterMap fun m => if standingReviewSlot m then some (m.taskID, m.claim.gen) else none

/-- Runtime computable check: true iff NO archived/withdrawn slot
(`m.card.col == 5`) appears anywhere in the cumulative Git ancestry
`r.landedRoster`. Evaluates only runtime slot state, never reading `goal`. -/
def noWithdrawnInLanded (r : RemoteTarget) (members : List MemberSlot) : Bool :=
  r.landedRoster.all fun p =>
    members.all fun m => !(m.taskID == p.1 && m.card.col == 5)

/-- True iff the remote target has been reviewed, its latest landed commit
roster (`r.lastRoster`) exactly matches the current live standing review
contributors (`rosterPairs members`), AND the cumulative Git ancestry
(`r.landedRoster`) contains NO withdrawn/archived (`col = 5`) member. -/
def remoteRosterClean (r : RemoteTarget) (members : List MemberSlot) : Bool :=
  r.reviewed && (r.lastRoster == rosterPairs members) && noWithdrawnInLanded r members

/-- Permanent cumulative Git remote taint predicate (`PMQA-011` Scheme 1):
some already-landed entry `(tid, g)` in the cumulative Git ancestry
`s.remote.landedRoster` belongs to a withdrawn/archived member (`m.card.col = 5`).
Normal deliverable member takeovers (`g < m.claim.gen`) do NOT taint the remote
and can legitimately re-integrate on top of the current target tip. -/
def RemoteTainted (s : MultiState) : Prop :=
  ∃ p ∈ s.remote.landedRoster, ∃ m ∈ s.members, m.taskID = p.1 ∧ m.card.col = 5

/-- Exact minimal non-taint precondition for reachable-prefix progress under
cumulative Git ancestry (`PMQA-011` Scheme 1): no `.cancel` member's work has
already landed in `s.remote.landedRoster`. Permits arbitrary deliverable member
takeovers (including after a push landed and before confirmation), coordinator
takeovers, target takeovers, and multi-push CAS races — excluding ONLY prefixes
where a withdrawn/cancelled member's work already entered Git history. -/
def NoCancelLanded (s : MultiState) : Prop :=
  ∀ p ∈ s.remote.landedRoster, ∀ m ∈ s.members, m.taskID = p.1 → m.goal ≠ .cancel

/-- Filter the reserved snapshot against live runtime member standing at
confirmation time. Any member withdrawn/archived after reservation (including
mid-push) fails `standingReviewSlot` and is excluded from the committed record. -/
def confirmMemberMap (reserved : Nat → Option Nat) (members : List MemberSlot) : Nat → Option Nat :=
  fun tid =>
    match members.find? (fun m => m.taskID == tid) with
    | some m =>
      if standingReviewSlot m && reserved tid == some m.claim.gen then
        some m.claim.gen
      else none
    | none => none

/-- A member is ready for review/reservation. A `.cancel` member is either
already archived with an authorized cancellation record or still standing in
review (modeling post-reservation / mid-push withdrawal races). A `.deliver`
member is either already `done` (col 4) or in `review` (col 3) passing
`ServerClaim.standing`, `ServerDelivery.guard`, and `MemberDelivery.publication`. -/
def MemberReadyForIntegration (b : MultiBounds) (m : MemberSlot) : Prop :=
  match m.goal with
  | .cancel =>
    (m.card.col = 5 ∧ m.card.exc = true ∧ m.claim.held = false ∧
      m.archivedRecord = some cancelledRecord ∧ m.receiptGen = none) ∨
    (standingReviewSlot m = true ∧
      step ServerClaim.M b.claimParams (ServerClaim.enc m.claim) ⟨"standing", [natV m.claim.gen]⟩ ≠ none ∧
      step ServerDelivery.M b.deliveryParams (ServerDelivery.enc m.delivery)
        ⟨"guard", [boolV true, boolV true, natV m.claim.gen, natV m.cardRev]⟩ ≠ none)
  | .deliver =>
    (m.card.col = 4 ∧ m.claim.held = false ∧ m.dispatch.rcmp = true ∧ m.receiptGen.isSome) ∨
    (m.card.col = 3 ∧ m.card.exc = false ∧ m.claim.held = true ∧ m.archivedRecord = none ∧
      step ServerClaim.M b.claimParams (ServerClaim.enc m.claim) ⟨"standing", [natV m.claim.gen]⟩ ≠ none ∧
      step ServerDelivery.M b.deliveryParams (ServerDelivery.enc m.delivery)
        ⟨"guard", [boolV true, boolV true, natV m.claim.gen, natV m.cardRev]⟩ ≠ none ∧
      memberAccepts "publication"
        [m.delivery.pur != 0, m.delivery.pur == 2, m.delivery.rrev == m.cardRev,
         m.delivery.rgen == m.claim.gen, m.cycleBound] = true)

def UnfinishedDeliver (m : MemberSlot) : Prop :=
  m.goal = .deliver ∧ m.card.col ≠ 4

/-- Attach a freshly confirmed integration receipt to every standing review member
present in `confirmedMap`. Checks only live runtime state via `standingReviewSlot`,
never the static `goal` label; withdrawn/archived members receive no receipt. -/
def attachReceipts (tgen : Nat) (confirmedMap : Nat → Option Nat) (ms : List MemberSlot) : List MemberSlot :=
  ms.map fun m =>
    if standingReviewSlot m && confirmedMap m.taskID == some m.claim.gen then
      { m with receiptGen := some tgen, receiptMemberGen := some m.claim.gen }
    else m

/-- Replace element at index `idx` in a list. -/
def setSlot (ms : List MemberSlot) (idx : Nat) (m' : MemberSlot) : List MemberSlot :=
  ms.set idx m'

/-- Helper checking that a member holds a valid committed integration receipt
matching its CURRENT claim generation directly through `MemberDelivery.receiptMember`
and `CompletionEvidence.receiptMember` without redundant conjuncts. -/
def HasCurrentReceipt (s : MultiState) (m : MemberSlot) (rg : Nat) (ce : CommittedExec) : Prop :=
  m.receiptGen = some rg ∧
  s.committedExecs rg = some ce ∧
  ce.record.gen = rg ∧
  memberAccepts "receiptMember"
    [ce.record.ph == 3 && ce.record.st == 3 && ce.record.pu == 3 && ce.record.ob,
     m.goal == .deliver && m.card.col != 5,
     ce.memberGens m.taskID == some m.claim.gen] = true ∧
  completionAccepts "receiptMember"
    [boolV (ce.memberGens m.taskID == some m.claim.gen),
     boolV (m.receiptMemberGen == some m.claim.gen),
     boolV (ce.record.ob && m.receiptGen == some ce.record.gen)] = true

/-- State-dependent cancellation guard directly evaluating `CompletionEvidence`
and `MemberDelivery.archiveDecision` on the actual member slot and candidate
`ArchiveRecord`. -/
def CancelEvidenceGuard (m : MemberSlot) (rec : ArchiveRecord) : Prop :=
  let targetEnum : Nat := if rec.column == 5 then 3 else 0
  let resEnum : Nat := resultCode rec.result
  let fromDone : Bool := m.card.col == 4
  completionAccepts "explicitResult" [enumV targetEnum, enumV resEnum, boolV fromDone] = true ∧
  completionAccepts "terminationRecord" [enumV targetEnum] = true ∧
  completionAccepts "terminationDecision" [boolV rec.reason, boolV (rec.reference != .missing)] = true ∧
  completionAccepts "archiveStanding" [enumV targetEnum, enumV resEnum, boolV fromDone] = true ∧
  completionAccepts "needsDuplicateTarget" [enumV resEnum] = false ∧
  completionAccepts "storedTerminalResult" [enumV targetEnum, enumV resEnum] = true ∧
  memberAccepts "archiveDecision"
    [rec.reason, rec.result == .cancelled, rec.reference != .missing, rec.reference == .authorized] = true

/-- Exact cumulative Git compare-and-swap update (`--force-with-lease=<expectedRef>`)
on `RemoteTarget`. When `r.ref == expectedRef`, advances `ref` to `targetRef`,
sets `reviewed := true`, increments `advances`, records `some execGen`,
accumulates `r.landedRoster ++ roster` to model Git commit ancestry
(`internal/remote/integrate.go:80`, `worktree.go:57`, `transport_origin.go:38`),
and records `lastRoster := roster` for the latest commit's contributor set.
Competing pushes at a stale `expectedRef` are Git CAS no-ops. -/
def applyRemoteCAS (r : RemoteTarget) (expectedRef targetRef execGen : Nat)
    (roster : List (Nat × Nat)) : RemoteTarget :=
  if r.ref == expectedRef then
    ⟨targetRef, true, r.advances + 1, some execGen, r.landedRoster ++ roster, roster⟩
  else r

/-- Update a single in-flight push attempt at index `idx`. -/
def settleAttemptAt (ps : List InFlightAttempt) (idx : Nat) : List InFlightAttempt :=
  match ps[idx]? with
  | some a => ps.set idx { a with settled := true }
  | none => ps

/-- Single-step transition relation of the generalized multi-takeover workflow.
Every step directly invokes the real production machine `step` functions. -/
inductive MultiTakeoverStep : MultiState → MultiState → Prop
  -- 1. Member lifecycle & intake
  | advanceToTodo {s : MultiState} {idx : Nat} {m : MemberSlot} {c' : CardLifecycle.Card}
      (hGet : s.members[idx]? = some m)
      (hCol : m.card.col = 0)
      (hMove : step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc m.card)
        ⟨"move", [enumV 1, boolV true]⟩ = some (CardLifecycle.enc c')) :
      MultiTakeoverStep s { s with members := setSlot s.members idx { m with card := c' } }

  /-- An order-backed start publishes the working revision here. The abstract
  claim used in group-only traces leaves publication to the delivery path. -/
  | claimMember {s : MultiState} {idx : Nat} {m : MemberSlot}
      {c' : CardLifecycle.Card} {cl' : ServerClaim.Cl}
      (publish : Bool) (hGet : s.members[idx]? = some m)
      (hCol : m.card.col = 1)
      (hMove : step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc m.card)
        ⟨"move", [enumV 2, boolV true]⟩ = some (CardLifecycle.enc c'))
      (hClaim : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"claim", [boolV true]⟩ = some (ServerClaim.enc cl')) :
      MultiTakeoverStep s { s with members := setSlot s.members idx { m with
        card := c', claim := cl', cardRev := if publish then m.cardRev + 1 else m.cardRev } }

  | submitMember {s : MultiState} {idx : Nat} {m : MemberSlot}
      {c' : CardLifecycle.Card} {dl' : ServerDelivery.Dl}
      (g tg : Nat)
      (hGet : s.members[idx]? = some m)
      (hCol : m.card.col = 2)
      (hUnbound : m.dispatch.bound = false)
      (hWrite : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"write", [natV g, natV tg, boolV false]⟩ = some (ServerClaim.enc m.claim))
      (hStand : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"standing", [natV g]⟩ = some (ServerClaim.enc m.claim))
      (hMove : step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc m.card)
        ⟨"move", [enumV 3, boolV true]⟩ = some (CardLifecycle.enc c'))
      (hPub : step ServerDelivery.M s.bounds.deliveryParams (ServerDelivery.enc m.delivery)
        ⟨"publish", [boolV true, boolV true, boolV false, natV g, natV m.claim.gen,
          natV (m.cardRev + 1), natV (m.cardRev + 1)]⟩ = some (ServerDelivery.enc dl'))
      (hMemPub : memberAccepts "publication"
        [dl'.pur != 0, dl'.pur == 2, dl'.rrev == m.cardRev + 1, dl'.rgen == m.claim.gen,
         g == m.claim.gen] = true)
      (spec : TaskGit) (valid : spec.valid = true) :
      MultiTakeoverStep s { s with
        members := setSlot s.members idx
          { m with git := spec, card := c', delivery := dl', cardRev := m.cardRev + 1, cycleBound := true } }

  | editSpec {s : MultiState} {idx : Nat} {m : MemberSlot} (q : SpecEdit)
      (hGet : s.members[idx]? = some m) (review : m.card.col = 3)
      (auth : q.authorized s.bounds m ∧ freeReceipt s q.scopedKey = true) :
      MultiTakeoverStep s {s with
        members := setSlot s.members idx (q.apply m)
        specReceipts := (q,q.apply m) :: s.specReceipts}

  | republishMember {s : MultiState} {idx : Nat} {m : MemberSlot}
      {dl' : ServerDelivery.Dl}
      (g tg : Nat)
      (hGet : s.members[idx]? = some m)
      (hDel : m.goal = .deliver)
      (hCol : m.card.col = 3)
      (hUnbound : m.dispatch.bound = false)
      (hWrite : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"write", [natV g, natV tg, boolV false]⟩ = some (ServerClaim.enc m.claim))
      (hStand : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"standing", [natV g]⟩ = some (ServerClaim.enc m.claim))
      (hPub : step ServerDelivery.M s.bounds.deliveryParams (ServerDelivery.enc m.delivery)
        ⟨"publish", [boolV true, boolV true, boolV false, natV g, natV m.claim.gen,
          natV (m.cardRev + 1), natV (m.cardRev + 1)]⟩ = some (ServerDelivery.enc dl'))
      (hMemPub : memberAccepts "publication"
        [dl'.pur != 0, dl'.pur == 2, dl'.rrev == m.cardRev + 1, dl'.rgen == m.claim.gen,
         g == m.claim.gen] = true) :
      MultiTakeoverStep s { s with
        members := setSlot s.members idx
          { m with delivery := dl', cardRev := m.cardRev + 1, cycleBound := true } }

  | archiveCancelMember {s : MultiState} {idx : Nat} {m : MemberSlot}
      {c' : CardLifecycle.Card} {cl' : ServerClaim.Cl}
      (rec : ArchiveRecord)
      (hGet : s.members[idx]? = some m)
      (hCan : m.goal = .cancel)
      (hCol : m.card.col < 4)
      (hGuard : CancelEvidenceGuard m rec)
      (hRetain : memberAccepts "retainWithdrawal" [m.inGroup, c'.col == 5] = true)
      (hMove : step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc m.card)
        ⟨"move", [enumV 5, boolV true]⟩ = some (CardLifecycle.enc c'))
      (hClaim : (m.claim.held = false ∧ cl' = m.claim) ∨
        (m.claim.held = true ∧
          step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
            ⟨"leave", [natV m.claim.gen, natV m.claim.gen, boolV true]⟩ = some (ServerClaim.enc cl'))) :
      MultiTakeoverStep s { s with
        members := setSlot s.members idx
          { m with card := c', claim := cl', archivedRecord := some rec,
                   receiptGen := none, receiptMemberGen := none } }

  | withdrawAfterReserve {s : MultiState} {idx : Nat} {m : MemberSlot}
      {c' : CardLifecycle.Card} {cl' : ServerClaim.Cl}
      (rec : ArchiveRecord)
      (hGet : s.members[idx]? = some m)
      (hCan : m.goal = .cancel)
      (hCol : m.card.col = 3)
      (hTargetActive : s.target.st = 1 ∧ (s.target.ph = 1 ∨ s.target.ph = 2))
      (hReserved : s.reservedMembers m.taskID = some m.claim.gen)
      (hGuard : CancelEvidenceGuard m rec)
      (hRetain : memberAccepts "retainWithdrawal" [m.inGroup, c'.col == 5] = true)
      (hMove : step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc m.card)
        ⟨"move", [enumV 5, boolV true]⟩ = some (CardLifecycle.enc c'))
      (hLeave : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"leave", [natV m.claim.gen, natV m.claim.gen, boolV true]⟩ = some (ServerClaim.enc cl')) :
      MultiTakeoverStep s { s with
        members := setSlot s.members idx
          { m with card := c', claim := cl', archivedRecord := some rec,
                   receiptGen := none, receiptMemberGen := none } }

  -- 2. Arbitrary finite card holder (`ServerClaim`) takeovers & lifecycle
  | expireMember {s : MultiState} {idx : Nat} {m : MemberSlot} {cl' : ServerClaim.Cl}
      (hGet : s.members[idx]? = some m)
      (hExp : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"expire", []⟩ = some (ServerClaim.enc cl')) :
      MultiTakeoverStep s { s with members := setSlot s.members idx { m with claim := cl' } }

  | renewMember {s : MultiState} {idx : Nat} {m : MemberSlot} {cl' : ServerClaim.Cl}
      (g tg : Nat)
      (hGet : s.members[idx]? = some m)
      (hRen : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"renew", [natV g, natV tg]⟩ = some (ServerClaim.enc cl')) :
      MultiTakeoverStep s { s with members := setSlot s.members idx { m with claim := cl' } }

  | releaseMember {s : MultiState} {idx : Nat} {m : MemberSlot} {cl' : ServerClaim.Cl}
      (g tg : Nat)
      (hGet : s.members[idx]? = some m)
      (hRel : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"release", [natV g, natV tg]⟩ = some (ServerClaim.enc cl')) :
      MultiTakeoverStep s { s with members := setSlot s.members idx { m with claim := cl' } }

  | auditMember {s : MultiState} {idx : Nat} {m : MemberSlot} {cl' : ServerClaim.Cl}
      (expected : Nat)
      (hGet : s.members[idx]? = some m)
      (hAud : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"audit", [natV expected, boolV true]⟩ = some (ServerClaim.enc cl')) :
      MultiTakeoverStep s { s with
        members := setSlot s.members idx { m with claim := cl', cycleBound := false } }

  | takeoverMember {s : MultiState} {idx : Nat} {m : MemberSlot} {cl' : ServerClaim.Cl}
      (expected g tg : Nat) (restart : Bool)
      (hGet : s.members[idx]? = some m)
      (hTk : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"takeover", [natV expected, boolV true, boolV restart, natV g, natV tg]⟩ = some (ServerClaim.enc cl')) :
      MultiTakeoverStep s { s with
        members := setSlot s.members idx { m with claim := cl', cycleBound := false } }

  | reclaimMember {s : MultiState} {idx : Nat} {m : MemberSlot}
      {c' : CardLifecycle.Card} {cl' : ServerClaim.Cl}
      (expected g tg : Nat) (restart : Bool)
      (hGet : s.members[idx]? = some m)
      (hCol : m.card.col = 3)
      (hMove : step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc m.card)
        ⟨"move", [enumV 2, boolV true]⟩ = some (CardLifecycle.enc c'))
      (hTk : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"takeover", [natV expected, boolV true, boolV restart, natV g, natV tg]⟩ = some (ServerClaim.enc cl')) :
      MultiTakeoverStep s { s with
        members := setSlot s.members idx { m with card := c', claim := cl', cycleBound := false } }

  -- 3. Joint review admission & sealing
  | sealReview {s : MultiState}
      (hStage : s.review = .intake)
      (hLive : 0 < (goals s).count .deliver)
      (hReady : ∀ m ∈ s.members, MemberReadyForIntegration s.bounds m) :
      MultiTakeoverStep s { s with review := .reviewed }

  -- 4. Arbitrary finite coordinator lease (`ServerGroupLease`) takeovers
  | claimCoord {s : MultiState} {gl' : ServerGroupLease.Gl}
      (expected : Nat) (room decision : Bool)
      (hClaim : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
        ⟨"claim", [boolV false, natV 0, natV 0, boolV false, boolV false, natV expected,
          boolV room, boolV decision]⟩ = some (ServerGroupLease.enc gl')) :
      MultiTakeoverStep s { s with coord := gl' }

  | renewCoord {s : MultiState} {gl' : ServerGroupLease.Gl}
      (g tg : Nat)
      (hRen : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
        ⟨"renew", [boolV true, natV g, natV tg]⟩ = some (ServerGroupLease.enc gl')) :
      MultiTakeoverStep s { s with coord := gl' }

  | expireCoord {s : MultiState} {gl' : ServerGroupLease.Gl}
      (hExp : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
        ⟨"expire", []⟩ = some (ServerGroupLease.enc gl')) :
      MultiTakeoverStep s { s with coord := gl' }

  | stopCoord {s : MultiState} {gl' : ServerGroupLease.Gl}
      (g tg : Nat)
      (hObs : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
        ⟨"observe", [boolV true, natV g, natV tg, boolV true]⟩ = some (ServerGroupLease.enc gl')) :
      MultiTakeoverStep s { s with coord := gl' }

  | releaseCoord {s : MultiState} {gl' : ServerGroupLease.Gl}
      (g tg : Nat)
      (hRel : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
        ⟨"release", [boolV true, natV g, natV tg]⟩ = some (ServerGroupLease.enc gl')) :
      MultiTakeoverStep s { s with coord := gl' }

  -- 5. Protocol 8 paged upload (`RosterAssembly`) for `> 256` rosters
  | startPagedUpload {s : MultiState} (pages : List MultiUploadPage)
      (hRev : s.review = .reviewed)
      (hNone : s.upload = none)
      (hLarge : ¬ fits (goals s))
      (hCoord : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
        ⟨"standing", [natV s.coord.gen]⟩ = some (ServerGroupLease.enc s.coord))
      (hOrd : uploadOrdered pages)
      (hVers : uploadPageMembers pages = currentVersions s)
      (hGoals : uploadPageGoals pages = goals s) :
      MultiTakeoverStep s { s with upload := some ⟨[], pages, true, s.coord.gen⟩ }

  | storeUploadPart {s : MultiState} {u : UploadSession}
      {page : MultiUploadPage} {rest : List MultiUploadPage} (idx : Nat)
      (hU : s.upload = some u)
      (hRem : u.remaining = page :: rest)
      (hApp : RosterAssembly.appendPage idx u.stored.length
        (u.stored.length + (page :: rest).length) true = true) :
      MultiTakeoverStep s { s with upload := some { u with stored := u.stored ++ [page], remaining := rest } }

  | repeatUploadPart {s : MultiState} {u : UploadSession}
      (idx : Nat) (page : MultiUploadPage)
      (hU : s.upload = some u)
      (hRep : RosterAssembly.repeatPage u.stored idx page = true) :
      MultiTakeoverStep s s

  | expireUpload {s : MultiState} {u : UploadSession}
      (hU : s.upload = some u)
      (hFresh : u.fresh = true) :
      MultiTakeoverStep s { s with upload := some { u with fresh := false } }

  | refreshUpload {s : MultiState} {u : UploadSession}
      (hU : s.upload = some u)
      (hCoord : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
        ⟨"standing", [natV s.coord.gen]⟩ = some (ServerGroupLease.enc s.coord))
      (hRef : RosterAssembly.refresh true true true true
        (RosterAssembly.sameMembers (uploadPageMembers (u.stored ++ u.remaining)) (currentVersions s)) = true) :
      MultiTakeoverStep s { s with upload := some { u with fresh := true, coordGen := s.coord.gen } }

  | abortUpload {s : MultiState} {u : UploadSession}
      (hU : s.upload = some u) :
      MultiTakeoverStep s { s with upload := none }

  -- 6. Target reservation, multi-push CAS race & arbitrary target takeovers
  | reserveDirect {s : MultiState} {it' : ServerIntegration.It}
      (expGen expRev actorGen : Nat) (roomGen roomRev contained : Bool)
      (hRev : s.review = .reviewed)
      (hFit : fits (goals s))
      (hLive : 0 < (goals s).count .deliver)
      (hReady : ∀ m ∈ s.members, MemberReadyForIntegration s.bounds m)
      (hCont : contained = remoteRosterClean s.remote s.members)
      (hCoord : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
        ⟨"standing", [natV actorGen]⟩ = some (ServerGroupLease.enc s.coord))
      (hGuard : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"claimGuard", [boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc s.target))
      (hClaim : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"claim", [natV expGen, natV expRev, boolV roomGen, boolV roomRev, boolV false,
          boolV true, boolV true, natV actorGen, enumV 3, boolV contained]⟩ = some (ServerIntegration.enc it')) :
      MultiTakeoverStep s { s with
        target := it', reservedRef := s.remote.ref, reservedMembers := rosterMemberMap s.members }

  | reserveFromUpload {s : MultiState} {u : UploadSession} {it' : ServerIntegration.It}
      (expGen expRev actorGen : Nat) (roomGen roomRev contained : Bool)
      (hRev : s.review = .reviewed)
      (hU : s.upload = some u)
      (hDoneRem : u.remaining = [])
      (hCoordMatch : u.coordGen = actorGen)
      (hFresh : RosterAssembly.freshClaim u.fresh = true)
      (hReadyUp : RosterAssembly.acceptsSnapshot true (!u.stored.isEmpty) true true true
        (uploadPageMembers u.stored) (currentVersions s) = true)
      (hLive : 0 < (goals s).count .deliver)
      (hReady : ∀ m ∈ s.members, MemberReadyForIntegration s.bounds m)
      (hCont : contained = remoteRosterClean s.remote s.members)
      (hCoord : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
        ⟨"standing", [natV actorGen]⟩ = some (ServerGroupLease.enc s.coord))
      (hGuard : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"claimGuard", [boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc s.target))
      (hClaim : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"claim", [natV expGen, natV expRev, boolV roomGen, boolV roomRev, boolV false,
          boolV true, boolV true, natV actorGen, enumV 3, boolV contained]⟩ = some (ServerIntegration.enc it')) :
      MultiTakeoverStep s { s with
        upload := none, target := it', reservedRef := s.remote.ref, reservedMembers := rosterMemberMap s.members }

  | renewTarget {s : MultiState} {it' : ServerIntegration.It}
      (g tg ag : Nat)
      (hCoord : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
        ⟨"standing", [natV ag]⟩ = some (ServerGroupLease.enc s.coord))
      (hRen : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"renew", [boolV true, natV g, natV tg, boolV true, boolV true, natV ag,
          boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc it')) :
      MultiTakeoverStep s { s with target := it' }

  | expireTarget {s : MultiState} {it' : ServerIntegration.It}
      (hExp : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"expire", []⟩ = some (ServerIntegration.enc it')) :
      MultiTakeoverStep s { s with target := it' }

  | releaseTarget {s : MultiState} {it' : ServerIntegration.It}
      (g tg expRev : Nat) (room : Bool)
      (hGuard : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"guardRelease", [boolV true, natV g, natV tg, boolV true, boolV true]⟩ = some (ServerIntegration.enc s.target))
      (hRel : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"release", [boolV true, natV g, natV tg, boolV true, natV expRev, boolV room,
          boolV true, boolV false, boolV true]⟩ = some (ServerIntegration.enc it')) :
      MultiTakeoverStep s { s with target := it' }

  | recordPushIntent {s : MultiState} {it' : ServerIntegration.It}
      (g tg ag expRev : Nat) (room : Bool)
      (hCoord : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
        ⟨"standing", [natV ag]⟩ = some (ServerGroupLease.enc s.coord))
      (hGuard : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"guard", [boolV true, natV g, natV tg, boolV true, boolV true, natV ag,
          boolV true, boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc s.target))
      (hPush : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"pushing", [boolV true, natV g, natV tg, boolV true, boolV true, natV ag,
          boolV true, boolV true, natV expRev, boolV room, boolV true, boolV true]⟩ = some (ServerIntegration.enc it')) :
      MultiTakeoverStep s { s with
        target := it'
        inFlightPushes := s.inFlightPushes ++ [⟨it'.gen, it'.au, s.reservedRef, s.reservedRef + 1, rosterPairs s.members, false⟩] }

  | applyCurrentPush {s : MultiState} {idx : Nat} {att : InFlightAttempt}
      (hGet : s.inFlightPushes[idx]? = some att)
      (hUnsettled : att.settled = false)
      (hCoord : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
        ⟨"standing", [natV att.authGen]⟩ = some (ServerGroupLease.enc s.coord))
      (hGuard : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"guard", [boolV true, natV att.execGen, natV att.execGen, boolV true, boolV true,
          natV att.authGen, boolV true, boolV true, boolV true, boolV true]⟩ =
        some (ServerIntegration.enc s.target)) :
      MultiTakeoverStep s { s with
        inFlightPushes := settleAttemptAt s.inFlightPushes idx
        remote := applyRemoteCAS s.remote att.expectedRef att.targetRef att.execGen att.roster }

  | applyRacedPush {s : MultiState} {idx : Nat} {att : InFlightAttempt}
      (hGet : s.inFlightPushes[idx]? = some att)
      (hUnsettled : att.settled = false)
      (hFenced : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"guard", [boolV true, natV att.execGen, natV att.execGen, boolV true, boolV true,
          natV att.authGen, boolV true, boolV true, boolV true, boolV true]⟩ = none) :
      MultiTakeoverStep s { s with
        inFlightPushes := settleAttemptAt s.inFlightPushes idx
        remote := applyRemoteCAS s.remote att.expectedRef att.targetRef att.execGen att.roster }

  | confirmTarget {s : MultiState} {it' : ServerIntegration.It}
      (g tg ag expRev : Nat) (room : Bool)
      (hRemoteClean : remoteRosterClean s.remote s.members = true)
      (hRemoteReserved : ∀ p ∈ s.remote.lastRoster, s.reservedMembers p.1 = some p.2)
      (hRemoteOwner : s.target.ct = true ∨ s.remote.landedExecGen = some s.target.gen)
      (hCoord : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
        ⟨"standing", [natV ag]⟩ = some (ServerGroupLease.enc s.coord))
      (hGuard : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"guard", [boolV true, natV g, natV tg, boolV true, boolV true, natV ag,
          boolV true, boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc s.target))
      (hConf : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
        ⟨"confirm", [boolV true, natV g, natV tg, boolV true, boolV true, natV ag,
          boolV true, boolV true, natV expRev, boolV room, boolV true, boolV true, boolV true]⟩ =
        some (ServerIntegration.enc it')) :
      MultiTakeoverStep s { s with
        target := it'
        committedExecs := fun k => if k == it'.gen then some ⟨it', confirmMemberMap s.reservedMembers s.members⟩ else s.committedExecs k
        members := attachReceipts it'.gen (confirmMemberMap s.reservedMembers s.members) s.members }

  -- 7. Member wrap-up & completion (with expiry retry & takeover isolation)
  | prepareWrap {s : MultiState} {idx : Nat} {m : MemberSlot} {rg : Nat} {ce : CommittedExec}
      {dp' : Dispatch.Dp}
      (hGet : s.members[idx]? = some m)
      (hCol : m.card.col = 3)
      (hStand : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"standing", [natV m.claim.gen]⟩ = some (ServerClaim.enc m.claim))
      (hRec : HasCurrentReceipt s m rg ce)
      (hWrapEv : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc ce.record)
        ⟨"wrapUp", [boolV false, boolV true, boolV true, natV rg, boolV true, boolV true, boolV true,
          boolV true, boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc ce.record))
      (hPrep : step Dispatch.M s.bounds.dispatchParams (Dispatch.enc m.dispatch)
        ⟨"prepare", [enumV 2, enumV 1, boolV true, boolV true]⟩ = some (Dispatch.enc dp'))
      (source : WrapSource) :
      MultiTakeoverStep s { s with
        members := setSlot s.members idx
          { m with dispatch := dp', dispatchRecord := some (preparedDispatch m rg dp' source) } }

  | endWrap {s : MultiState} {idx : Nat} {m : MemberSlot} {dp' : Dispatch.Dp}
      (decided toFailed : Bool)
      (hGet : s.members[idx]? = some m)
      (hEnd : step Dispatch.M s.bounds.dispatchParams (Dispatch.enc m.dispatch)
        ⟨"end", [natV m.dispatch.round, natV m.dispatch.epoch, boolV true, boolV true, boolV true,
          boolV decided, boolV toFailed]⟩ = some (Dispatch.enc dp')) :
      MultiTakeoverStep s { s with members := setSlot s.members idx { m with dispatch := dp' } }

  | acceptWrap {s : MultiState} {idx : Nat} {m : MemberSlot}
      {dp' : Dispatch.Dp} {c' : CardLifecycle.Card}
      (g tg : Nat)
      (hGet : s.members[idx]? = some m)
      (hCol : m.card.col = 3)
      (hWrite : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"write", [natV g, natV tg, boolV false]⟩ = some (ServerClaim.enc m.claim))
      (hAcc : step Dispatch.M s.bounds.dispatchParams (Dispatch.enc m.dispatch)
        ⟨"accept", [natV m.dispatch.round, natV m.dispatch.epoch, boolV true, boolV true, boolV true]⟩ =
        some (Dispatch.enc dp'))
      (hMove : step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc m.card)
        ⟨"move", [enumV 2, boolV true]⟩ = some (CardLifecycle.enc c')) :
      MultiTakeoverStep s { s with members := setSlot s.members idx { m with dispatch := dp', card := c' } }

  | finishMember {s : MultiState} {idx : Nat} {m : MemberSlot} {rg : Nat} {ce : CommittedExec}
      {dp1 dp2 : Dispatch.Dp} {cl' : ServerClaim.Cl} {c' : CardLifecycle.Card}
      (g tg : Nat) (res : Result)
      (hGet : s.members[idx]? = some m)
      (hCol : m.card.col = 2)
      (hRec : HasCurrentReceipt s m rg ce)
      (hWrapId : completionAccepts "wrapIdentity"
        [boolV false, boolV (ce.memberGens m.taskID == some m.claim.gen),
         boolV (m.receiptGen == some rg), boolV (m.receiptMemberGen == some m.claim.gen)] = true)
      (hDoneRes : completionAccepts "explicitResult"
        [enumV (if c'.col == 4 then 2 else 0), enumV (resultCode res), boolV (m.card.col == 4)] = true)
      (hComp : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc ce.record)
        ⟨"completion", [boolV true, boolV false, boolV false, boolV false, boolV true, boolV true]⟩ =
        some (ServerIntegration.enc ce.record))
      (hWrapEv : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc ce.record)
        ⟨"wrapUp", [boolV false, boolV true, boolV true, natV rg, boolV true, boolV true, boolV true,
          boolV true, boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc ce.record))
      (hDpComp : step Dispatch.M s.bounds.dispatchParams (Dispatch.enc m.dispatch)
        ⟨"complete", [natV m.dispatch.round, natV m.dispatch.epoch, boolV true, boolV true, boolV true,
          boolV true, boolV true, boolV true, boolV false, enumV 0]⟩ = some (Dispatch.enc dp1))
      (hDpSet : step Dispatch.M s.bounds.dispatchParams (Dispatch.enc dp1)
        ⟨"settle", [natV dp1.round, natV dp1.epoch, boolV true, enumV 0, boolV true]⟩ = some (Dispatch.enc dp2))
      (hLeave : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"leave", [natV g, natV tg, boolV false]⟩ = some (ServerClaim.enc cl'))
      (hMove : step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc m.card)
        ⟨"move", [enumV 4, boolV true]⟩ = some (CardLifecycle.enc c'))
      (bound : (completedDispatch m c'.col).isSome = true) :
      MultiTakeoverStep s { s with
        members := setSlot s.members idx
          { m with dispatch := dp2, claim := cl', card := c',
                   doneResult := some res, dispatchRecord := completedDispatch m c'.col } }

/-- Read terminal outcome of one member slot from authoritative persisted state. -/
def slotOutcome (s : MultiState) (m : MemberSlot) : Option Goal :=
  match m.goal with
  | .cancel =>
    if m.card.col == 5 && m.card.exc && !m.claim.held &&
       m.archivedRecord == some cancelledRecord && m.receiptGen.isNone then
      some .cancel
    else none
  | .deliver =>
    match m.receiptGen with
    | some rg =>
      match s.committedExecs rg with
      | some ce =>
        if m.card.col == 4 && !m.claim.held && m.dispatch.rcmp && m.dispatch.settled &&
           m.doneResult == some .completed &&
           m.receiptMemberGen == some m.claim.gen && ce.record.ph == 3 &&
           ce.record.st == 3 && ce.record.pu == 3 && ce.record.ob &&
           ce.memberGens m.taskID == some m.claim.gen then
          some .deliver
        else none
      | none => none
    | none => none

/-- Terminal outcome vector read back from the authoritative multi-takeover state. -/
def multiOutcomes (s : MultiState) : Option (List Goal) :=
  s.members.mapM (slotOutcome s)

/-- Explicit finite remaining headroom required for the progress suffix from `s`. -/
structure HasSuffixRoom (s : MultiState) : Prop where
  coordGenRoom : s.coord.gen + 1 ≤ s.bounds.maxCoordGen
  targetGenRoom : s.target.gen + 1 ≤ s.bounds.maxTargetGen
  targetRevRoom : s.target.rev + 4 ≤ s.bounds.maxTargetRev
  memberRoom : ∀ m ∈ s.members,
    m.claim.gen + 1 ≤ s.bounds.maxClaimGen ∧
    m.cardRev + 2 ≤ s.bounds.maxDeliveryRev ∧
    m.dispatch.round + 1 ≤ s.bounds.maxRound ∧
    m.dispatch.epoch + 1 ≤ s.bounds.maxEpoch

end KanderFormal.Proofs.MultiTakeoverModel
