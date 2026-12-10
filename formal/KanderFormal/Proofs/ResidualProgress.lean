import KanderFormal.Proofs.ResidualLedgerModel
import KanderFormal.Proofs.WorkflowProgress
import KanderFormal.Proofs.JointReviewProgress

/-!
Atomic unified workflow + residual ledger transition relation (`LabeledStep` /
`UnifiedStep`) coupling `ResidualLedger`, `ResidualEffective`, `CompletionEvidence`,
`Dispatch`, and `ResidualLedgerModel` with BOTH:
1. single-batch `WorkflowProgress` (`Board`), and
2. multi-batch rework / cross-round `prepared` fix-dispatch / post-seal reclaim
   `JointReviewProgress` (`JointState`).

Every write and terminal transition consumes actual production authorization facts:
- `recordOrdinary` / `recordGrant` / `completeWrap` verify the caller's
  `ExecAuth (round, epoch)` against `Machines.Dispatch.execEvent` (`author = true`),
  refusing `.prepared` / `.expired` dispatches, stale epochs, and mismatched rounds.
- `authorizeGrant` verifies `Machines.Dispatch.authorizeWrapUpEvent` on an open
  wrap-up round, strictly increments `execEpoch` (fencing the previous executor),
  and returns the wrap-up round to `.prepared` until accepted at the new epoch.
- `completeWrap` / `completeRepl0` / `completeRepl1` atomically enforce
  `CompletionEvidence.residualApplies` + `residualRecord` and snapshot review
  originals (`stageDoneResidualsStep`) in the same step as moving to `.done`.
- `archiveCancel` consumes the card's bound external `WithdrawalGrant`
  (`reason`, non-empty `decisionRef`, `refKind`), validates it via
  `WorkflowRecords.archiveWrite` / `readsCancelled`, and preserves the exact
  `decisionRef` in `cancelArchived` and `cardOutcomes`.
-/
namespace KanderFormal.Proofs.ResidualProgress

open KanderFormal ResidualLedger ResidualEffective CompletionEvidence ResidualLedgerModel
open WorkflowProgress WorkflowRecords JointReviewProgress

/-- Caller execution authorization presented to `RecordResiduals` / `Move Done`,
mirroring `board.ExecutionAuthorization` (`round = 0, epoch = 0` when unbound). -/
structure ExecAuth where
  round : Nat
  epoch : Nat
  deriving DecidableEq, Repr

/-- Card-bound explicit user withdrawal authorization required to archive a
`.cancel` card (`internal/board/update.go:109-124`). -/
structure WithdrawalGrant where
  reason : Bool
  decisionRef : String
  refKind : WorkflowRecords.Reference
  deriving DecidableEq, Repr

/-- Persisted cancellation archive record preserving the exact user decision
reference recorded in `LIFECYCLE_DECISION`. -/
structure ArchivedCancellation where
  record : WorkflowRecords.Cancellation
  decisionRef : String
  deriving DecidableEq, Repr

inductive CardTerminal where
  | done
  | archivedCancelled (record : WorkflowRecords.Cancellation) (decisionRef : String)
  deriving DecidableEq, Repr

inductive RequestedAction where
  | completeCardNoResiduals
  | completeCardWithOpenResiduals
  | completeCardUnderWrapUpGrant
  | writeAgentProposal
  | settleResidualDecision (targetState : Nat)
  | acceptPendingProposals
  | withdrawCancelCard
  deriving DecidableEq, Repr

def requiresHumanOrLeaderAuth : RequestedAction → Bool
  | .completeCardNoResiduals => false
  | .completeCardWithOpenResiduals => false
  | .completeCardUnderWrapUpGrant => false
  | .writeAgentProposal => false
  | .settleResidualDecision _ => true
  | .acceptPendingProposals => true
  | .withdrawCancelCard => true

inductive StepKind where
  | board | joint | intakeAdvance | archiveCancel | wrapAdvance | authorizeGrant
  | recordOrdinary | recordGrant | completeWrap | completeRepl0 | completeRepl1
  | proposeTriage | decideHuman | decideLeader | acceptHuman | acceptLeader
  | prune | deleteExternal
  deriving DecidableEq, Repr

def StepKind.isHumanOrLeaderTriage : StepKind → Bool
  | .decideHuman | .decideLeader | .acceptHuman | .acceptLeader => true
  | _ => false

structure MemberSlot where
  taskID : String
  groupID : String
  goal : WorkflowProgress.Goal
  startedAfterActivation : Bool
  reviewDisps : List ReviewDispInput
  holderClaimed : Bool
  execBound : Bool
  execRound : Nat
  execEpoch : Nat
  wrapUpGrantActive : Bool
  doneCommitted : Bool
  withdrawalAuth : Option WithdrawalGrant
  cancelArchived : Option ArchivedCancellation
  deriving DecidableEq, Repr

def expectedTerminalOfSlot (sl : MemberSlot) : CardTerminal :=
  match sl.goal with
  | .deliver => .done
  | .cancel =>
    .archivedCancelled WorkflowRecords.authorized
      (match sl.withdrawalAuth with | some auth => auth.decisionRef | none => "")

inductive FlowCore where
  | singleBatch (board : WorkflowProgress.Board)
  | jointReview (joint : JointReviewProgress.JointState)

def FlowCore.goals : FlowCore → List WorkflowProgress.Goal
  | .singleBatch b => WorkflowProgress.goals b
  | .jointReview j => JointReviewProgress.goals j

def FlowCore.outcomes : FlowCore → Option (List WorkflowProgress.Goal)
  | .singleBatch b => WorkflowProgress.outcomes b
  | .jointReview j => JointReviewProgress.outcomes j

structure UnifiedState where
  core : FlowCore
  slots : List MemberSlot
  ledger : ProjectLedger

def UnifiedState.goals (s : UnifiedState) : List WorkflowProgress.Goal := s.core.goals

def decisionView (s : UnifiedState) (taskID itemID : String) : Option Nat :=
  (s.ledger.cards taskID).map (fun c => itemEffectiveState c itemID)

def proposalView (s : UnifiedState) (taskID itemID : String) : Option LedgerTriage :=
  (s.ledger.cards taskID).bind (fun c => pendingProposalRec c itemID)

def cardOutcomes (s : UnifiedState) : Option (List CardTerminal) :=
  match s.core.outcomes with
  | none => none
  | some gs =>
    if s.slots.map MemberSlot.goal == gs then
      s.slots.mapM fun sl =>
        match sl.goal with
        | .deliver => if sl.doneCommitted then some .done else none
        | .cancel =>
          match sl.cancelArchived, sl.withdrawalAuth with
          | some ac, some auth =>
            if auth.decisionRef != "" && ac.decisionRef == auth.decisionRef &&
                WorkflowRecords.readsCancelled ac.record.val then
              some (.archivedCancelled ac.record ac.decisionRef)
            else none
          | _, _ => none
    else none

def replaceSlot (before : List MemberSlot) (sl' : MemberSlot) (after : List MemberSlot) :
    List MemberSlot :=
  before ++ [sl'] ++ after

def intakeToCol : WorkflowRecords.Intake → BoardCol
  | .backlog => .backlog | .todo => .todo | .working => .working | .review => .review

def wrapToCol : WorkflowRecords.Wrap → BoardCol
  | .waiting | .prepared | .expired => .review | .accepted => .working | .done => .done

def memberColOfBoard (b : WorkflowProgress.Board) (i : Nat) : Option BoardCol :=
  match b with
  | .intake xs =>
    match xs[i]? with
    | some (.task _ st) => some (intakeToCol st)
    | some (.archived _) => some .archived
    | none => none
  | .review gs _ | .transfer gs _ =>
    match gs[i]? with | some .deliver => some .review | some .cancel => some .archived | none => none
  | .uploading stored rest _ =>
    match (WorkflowProgress.pageGoals (stored ++ rest))[i]? with
    | some .deliver => some .review | some .cancel => some .archived | none => none
  | .received | .racing _ =>
    match WorkflowProgress.handoffRoster[i]? with
    | some .deliver => some .review | some .cancel => some .archived | none => none
  | .wrap xs =>
    match xs[i]? with
    | some none => some .archived | some (some w) => some (wrapToCol w) | none => none
  | .replacement _ doneA doneB =>
    match i with
    | 0 => some (if doneA then .done else .review)
    | 1 => some (if doneB then .done else .review)
    | 2 => some .archived
    | _ => none

def memberColOfCore (core : FlowCore) (i : Nat) : Option BoardCol :=
  match core with
  | .singleBatch b => memberColOfBoard b i
  | .jointReview (.delivery b) => memberColOfBoard b i
  | .jointReview j =>
    match (JointReviewProgress.goals j)[i]? with
    | some .deliver => some .review | some .cancel => some .archived | none => none

def wrapGrantWindow (core : FlowCore) (i : Nat) : Prop :=
  match core with
  | .singleBatch (.wrap xs) | .jointReview (.delivery (.wrap xs)) =>
    xs[i]? = some (some .prepared) ∨ xs[i]? = some (some .accepted)
  | _ => False

/-- Production `Dispatch.Dp` projection for a `.wrap` slot. -/
def wrapDpOf (w : WorkflowRecords.Wrap) (sl : MemberSlot) : Dispatch.Dp :=
  match w with
  | .waiting  => ⟨0, 0, false, 0, 2, false, false, false, false, false⟩
  | .prepared => ⟨sl.execRound, sl.execEpoch, true, 1, 2, false, false, false, sl.wrapUpGrantActive, false⟩
  | .accepted => ⟨sl.execRound, sl.execEpoch, true, 3, 2, false, true, false, sl.wrapUpGrantActive, false⟩
  | .expired  => ⟨sl.execRound, sl.execEpoch, true, 5, 2, false, false, false, sl.wrapUpGrantActive, false⟩
  | .done     => ⟨sl.execRound, sl.execEpoch, false, 4, 2, true, true, true, false, true⟩

/-- Production `Dispatch.Dp` projection for slot `i` in `core`: reads live
`Dispatch.Dp` directly from `.wrap` or `JointState.rework`, and unbound outside
dispatch-bound phases. -/
def execDpOf (core : FlowCore) (i : Nat) (sl : MemberSlot) : Dispatch.Dp :=
  match core with
  | .singleBatch (.wrap xs) | .jointReview (.delivery (.wrap xs)) =>
    match xs[i]? with
    | some (some w) => wrapDpOf w sl
    | _ => ⟨0, 0, false, 6, 2, true, false, false, false, false⟩
  | .jointReview (.rework _ _ _ _ _ _ _ _ _ execs rows _) =>
    match rows[i]? with
    | some r => execs.dispatch r.version.id
    | none => ⟨0, 0, false, 0, 0, false, false, false, false, false⟩
  | _ => ⟨0, 0, false, 0, 0, false, false, false, false, false⟩

def execAuthorParams (dp : Dispatch.Dp) (auth : ExecAuth) : Params :=
  fun k => if k == "maxRound" then max (max dp.round auth.round) 1
           else max (max dp.epoch auth.epoch) 1

/-- Direct call to the production `Machines.Dispatch` `exec` event with
`author = true`, mirroring `tx.requireExecution(s, in.Authorization, true)`
(`internal/board/residual_record.go:20`, `dispatch_receipt.go:17-41`). -/
def requireExecAuthor (dp : Dispatch.Dp) (auth : ExecAuth) (rec before : Bool) : Prop :=
  step Dispatch.M (execAuthorParams dp auth) (Dispatch.enc dp)
    ⟨"exec", [natV auth.round, natV auth.epoch, boolV rec, boolV before, boolV true]⟩ =
    some (Dispatch.enc dp)

theorem requireExecAuthor_iff (dp : Dispatch.Dp) (auth : ExecAuth) (rec before : Bool) :
    requireExecAuthor dp auth rec before ↔
      (dp.bound = false ∧ auth.round = 0 ∧ auth.epoch = 0) ∨
      (Dispatch.Fenced dp auth.round auth.epoch ∧ rec = true ∧ dp.ph = 3) := by
  unfold requireExecAuthor
  rw [Dispatch.step_exec]
  have h1 : auth.round ≤ execAuthorParams dp auth "maxRound" := by
    simp [execAuthorParams]; omega
  have h2 : auth.epoch ≤ execAuthorParams dp auth "maxEpoch" := by
    simp [execAuthorParams]; omega
  simp only [h1, h2, true_and, ite_eq_left_iff, reduceCtorEq, imp_false,
    Decidable.not_not, Bool.true_eq_false, false_or]
  constructor
  · rintro (hU | ⟨hF, hR, _, _, hPh⟩)
    · exact Or.inl hU
    · exact Or.inr ⟨hF, hR, hPh⟩
  · rintro (hU | ⟨hF, hR, hPh⟩)
    · exact Or.inl hU
    · exact Or.inr ⟨hF, hR, Or.inl hPh, Or.inr (Or.inr hPh), hPh⟩

def authorizeWrapUpParams (dp : Dispatch.Dp) (auth : ExecAuth) : Params :=
  fun k => if k == "maxRound" then max (max dp.round auth.round) 1
           else max (max (dp.epoch + 1) auth.epoch) 1

/-- Direct call to the production `Machines.Dispatch` `authorizeWrapUp` event
(`Machines/Dispatch.lean:195-203`), which verifies `Fenced`, `kd = wrapUp`,
`Open`, `grant = false`, active column, and stopped/decided-reclaimed exit,
strictly bumps `epoch`, sets `grant = true`, and returns `phase` to `prepared`. -/
def requireAuthorizeWrapUp (dp : Dispatch.Dp) (auth : ExecAuth) (colIdx exitIdx : Nat)
    (decided : Bool) : Prop :=
  step Dispatch.M (authorizeWrapUpParams dp auth) (Dispatch.enc dp)
    ⟨"authorizeWrapUp", [natV auth.round, natV auth.epoch, boolV true, boolV true,
      enumV colIdx, boolV true, boolV true, enumV exitIdx, boolV decided, boolV true, boolV true]⟩ =
    some (Dispatch.enc { dp with epoch := dp.epoch + 1, ph := 1, racc := false, rcmp := false, grant := true })

theorem requireAuthorizeWrapUp_iff (dp : Dispatch.Dp) (auth : ExecAuth)
    (colIdx exitIdx : Nat) (decided : Bool) :
    requireAuthorizeWrapUp dp auth colIdx exitIdx decided ↔
      colIdx < 3 ∧ colIdx ≠ 2 ∧ exitIdx < 3 ∧
      Dispatch.Fenced dp auth.round auth.epoch ∧
      dp.kd = 2 ∧ Dispatch.Open dp ∧ dp.grant = false ∧
      (exitIdx = 0 ∨ exitIdx = 1 ∧ decided = true) := by
  unfold requireAuthorizeWrapUp
  rw [Dispatch.step_authorize]
  have h1 : auth.round ≤ authorizeWrapUpParams dp auth "maxRound" := by
    simp [authorizeWrapUpParams]; omega
  have h2 : auth.epoch ≤ authorizeWrapUpParams dp auth "maxEpoch" := by
    simp [authorizeWrapUpParams]; omega
  have h3 : dp.epoch + 1 ≤ authorizeWrapUpParams dp auth "maxEpoch" := by
    simp [authorizeWrapUpParams]; omega
  simp only [h1, h2, h3, true_and, and_true, ite_eq_left_iff,
    reduceCtorEq, imp_false, Decidable.not_not]
  constructor
  · rintro ⟨hc, ho, hf, hk, hop, hg, hcne, hex⟩
    exact ⟨hc, hcne, ho, hf, hk, hop, hg, hex⟩
  · rintro ⟨hc, hcne, ho, hf, hk, hop, hg, hex⟩
    exact ⟨hc, ho, hf, hk, hop, hg, hcne, hex⟩

def nextWrapSlot (sl : MemberSlot) (w w' : WorkflowRecords.Wrap) : MemberSlot :=
  match w, w' with
  | .waiting, .prepared =>
    { sl with execBound := true, execRound := sl.execRound + 1, execEpoch := 1, wrapUpGrantActive := false }
  | .prepared, .accepted => sl
  | .prepared, .expired => { sl with wrapUpGrantActive := false }
  | _, _ => { sl with execBound := false, wrapUpGrantActive := false }

inductive NonTerminalBoardStep : WorkflowProgress.Board → WorkflowProgress.Board → Prop
  | openPlan {xs} (ready : xs = (xs.map WorkflowProgress.Member.goal).map WorkflowProgress.expected)
      (live : 0 < (xs.map WorkflowProgress.Member.goal).count .deliver)
      (accepted : WorkflowRecords.openReview = true) :
      NonTerminalBoardStep (.intake xs) (.review (xs.map WorkflowProgress.Member.goal) .running)
  | publish {gs} (ok : WorkflowRecords.publicationOK = true) :
      NonTerminalBoardStep (.review gs .running) (.review gs .published)
  | close {gs} (ok : WorkflowRecords.closeOK (gs.count .deliver) = true) :
      NonTerminalBoardStep (.review gs .published) (.review gs .closed)
  | seal {gs} (ok : WorkflowRecords.sealOK = true) :
      NonTerminalBoardStep (.review gs .closed) (.review gs .sealed)
  | reserve {gs} (bounded : WorkflowProgress.fits gs)
      (ok : WorkflowRecords.reserveOK (gs.count .deliver) = true) :
      NonTerminalBoardStep (.review gs .sealed) (.transfer gs GroupPushRecovery.start)
  | startUpload {pages} (large : ¬ WorkflowProgress.fits (WorkflowProgress.pageGoals pages))
      (sorted : WorkflowProgress.Ordered pages) :
      NonTerminalBoardStep (.review (WorkflowProgress.pageGoals pages) .sealed) (.uploading [] pages true)
  | storePart {stored page rest fresh} (index : Nat)
      (ok : RosterAssembly.appendPage index stored.length
        (stored.length + (page :: rest).length) (decide (WorkflowProgress.Ordered (stored ++ [page]))) = true) :
      NonTerminalBoardStep (.uploading stored (page :: rest) fresh) (.uploading (stored ++ [page]) rest fresh)
  | repeatPart {stored rest fresh} (index : Nat) (page : WorkflowProgress.UploadPage)
      (ok : RosterAssembly.repeatPage stored index page = true) :
      NonTerminalBoardStep (.uploading stored rest fresh) (.uploading stored rest fresh)
  | expireUpload {stored rest} :
      NonTerminalBoardStep (.uploading stored rest true) (.uploading stored rest false)
  | refreshUpload {stored rest} (current : List RosterAssembly.VersionedMember)
      (target revision generation : Bool)
      (ok : RosterAssembly.refresh true target revision generation
        (RosterAssembly.sameMembers ((stored ++ rest).flatMap (fun p => p.members.map Prod.fst)) current) = true) :
      NonTerminalBoardStep (.uploading stored rest false) (.uploading stored rest true)
  | claimUpload {stored fresh}
      (ticket : RosterAssembly.freshClaim fresh = true)
      (ready : RosterAssembly.claimReady true (!stored.isEmpty) true true true = true)
      (ok : WorkflowRecords.reserveOK ((WorkflowProgress.pageGoals stored).count .deliver) = true) :
      NonTerminalBoardStep (.uploading stored [] fresh)
        (.transfer (WorkflowProgress.pageGoals stored) GroupPushRecovery.start)
  | transport {gs s t} (op : GroupPushRecovery.Op)
      (ok : GroupPushRecovery.transferNext s op = some t) :
      NonTerminalBoardStep (.transfer gs s) (.transfer gs t)
  | receipts {gs s} (confirmed : GroupPushRecovery.receiptReady s = true) :
      NonTerminalBoardStep (.transfer gs s)
        (.wrap (gs.map fun g => match g with | .deliver => some .waiting | .cancel => none))
  | receiveOld :
      NonTerminalBoardStep (.transfer WorkflowProgress.handoffRoster
        {GroupPushRecovery.start with phase := GroupPushRecovery.Phase.pushing}) .received
  | applyReceived {t} (ok : GroupPushRecovery.transferNext
        {GroupPushRecovery.start with phase := GroupPushRecovery.Phase.pushing} .push = some t) :
      NonTerminalBoardStep .received (.transfer WorkflowProgress.handoffRoster t)
  | takeover (source : GroupDeliveryHandoff.handoffSource = true) :
      NonTerminalBoardStep .received (.racing [])
  | race {es} (e : InFlightPush.Event) :
      NonTerminalBoardStep (.racing es) (.racing (es ++ [e]))
  | replacementReceipt {es c} (ok : InFlightPush.confirmedMode (InFlightPush.replay es) = some c) :
      NonTerminalBoardStep (.racing es) (.replacement c false false)

inductive LiftBoardStep (R : WorkflowProgress.Board → WorkflowProgress.Board → Prop) :
    FlowCore → FlowCore → Prop
  | single {b b'} (h : R b b') : LiftBoardStep R (.singleBatch b) (.singleBatch b')
  | joint {b b'} (h : R b b') : LiftBoardStep R (.jointReview (.delivery b)) (.jointReview (.delivery b'))

def withBoard (core : FlowCore) (b' : WorkflowProgress.Board) : FlowCore :=
  match core with
  | .singleBatch _ => .singleBatch b'
  | .jointReview _ => .jointReview (.delivery b')

inductive LabeledStep : StepKind → UnifiedState → UnifiedState → Prop
  | stepNonTerminalBoard {core core' : FlowCore} {slots : List MemberSlot} {l : ProjectLedger}
      (h : LiftBoardStep NonTerminalBoardStep core core') :
      LabeledStep .board ⟨core, slots, l⟩ ⟨core', slots, l⟩
  | stepJointPreDelivery {j j' : JointReviewProgress.JointState} {slots : List MemberSlot} {l : ProjectLedger}
      (hPre : ∀ b, j ≠ .delivery b)
      (h : JointReviewProgress.JointStep j j') :
      LabeledStep .joint ⟨.jointReview j, slots, l⟩ ⟨.jointReview j', slots, l⟩
  | advanceIntakeMember {bs as : List WorkflowProgress.Member}
      {before after : List MemberSlot} {sl : MemberSlot} {l : ProjectLedger}
      {src dst : WorkflowRecords.Intake}
      (hIdx : bs.length = before.length)
      (hGoal : sl.goal = .deliver)
      (hAdm : WorkflowRecords.admission src dst = true) :
      LabeledStep .intakeAdvance
        ⟨.singleBatch (.intake (bs ++ [.task .deliver src] ++ as)), before ++ [sl] ++ after, l⟩
        ⟨.singleBatch (.intake (bs ++ [.task .deliver dst] ++ as)), before ++ [sl] ++ after,
          { l with boardCards := updateMap l.boardCards sl.taskID (some (intakeToCol dst)) }⟩
  | archiveCancelledMember {bs as : List WorkflowProgress.Member}
      {before after : List MemberSlot} {sl : MemberSlot} {l : ProjectLedger}
      {col : WorkflowRecords.Intake}
      (auth : WithdrawalGrant) (result : WorkflowRecords.Result)
      (rec : WorkflowRecords.ArchiveRecord)
      (hIdx : bs.length = before.length)
      (hGoal : sl.goal = .cancel)
      (hAuth : sl.withdrawalAuth = some auth)
      (hRefNonEmpty : auth.decisionRef ≠ "")
      (hWrite : WorkflowRecords.archiveWrite col result auth.reason auth.refKind = some rec)
      (hCan : WorkflowRecords.readsCancelled rec = true) :
      LabeledStep .archiveCancel
        ⟨.singleBatch (.intake (bs ++ [.task .cancel col] ++ as)), before ++ [sl] ++ after, l⟩
        ⟨.singleBatch (.intake (bs ++ [.archived ⟨rec, beq_iff_eq.mp hCan⟩] ++ as)),
          replaceSlot before { sl with cancelArchived := some ⟨⟨rec, beq_iff_eq.mp hCan⟩, auth.decisionRef⟩ } after,
          { l with boardCards := updateMap l.boardCards sl.taskID (some .archived) }⟩
  | advanceWrapMember {core : FlowCore} {bs as : List (Option WorkflowRecords.Wrap)}
      {before after : List MemberSlot} {sl : MemberSlot} {l : ProjectLedger}
      {w w' : WorkflowRecords.Wrap}
      (hCore : core = .singleBatch (.wrap (bs ++ [some w] ++ as)) ∨
               core = .jointReview (.delivery (.wrap (bs ++ [some w] ++ as))))
      (hIdx : bs.length = before.length)
      (hGoal : sl.goal = .deliver)
      (hNotDone : w' ≠ .done)
      (hWrap : WorkflowRecords.wrapStep w w' = true) :
      LabeledStep .wrapAdvance ⟨core, before ++ [sl] ++ after, l⟩
        ⟨withBoard core (.wrap (bs ++ [some w'] ++ as)),
          replaceSlot before (nextWrapSlot sl w w') after,
          { l with boardCards := updateMap l.boardCards sl.taskID (some (wrapToCol w')) }⟩
  | authorizeWrapUpGrant {core : FlowCore} {bs as : List (Option WorkflowRecords.Wrap)}
      {before after : List MemberSlot} {sl : MemberSlot} {l : ProjectLedger}
      {w : WorkflowRecords.Wrap} (auth : ExecAuth) (exitIdx : Nat) (decided : Bool)
      (hCore : core = .singleBatch (.wrap (bs ++ [some w] ++ as)) ∨
               core = .jointReview (.delivery (.wrap (bs ++ [some w] ++ as))))
      (hIdx : bs.length = before.length)
      (hGoal : sl.goal = .deliver)
      (hHolder : sl.holderClaimed = true)
      (hNotDone : sl.doneCommitted = false)
      (hAuth : requireAuthorizeWrapUp (wrapDpOf w sl) auth
        (if wrapToCol w == .working then 0 else if wrapToCol w == .review then 1 else 2)
        exitIdx decided) :
      LabeledStep .authorizeGrant ⟨core, before ++ [sl] ++ after, l⟩
        ⟨withBoard core (.wrap (bs ++ [some .prepared] ++ as)),
          replaceSlot before { sl with execEpoch := sl.execEpoch + 1, wrapUpGrantActive := true } after,
          { l with boardCards := updateMap l.boardCards sl.taskID (some .review) }⟩
  | recordOrdinary {core : FlowCore} {before after : List MemberSlot} {sl : MemberSlot}
      {l l' : ProjectLedger} {cur : List LedgerItem}
      (auth : ExecAuth) (noneFlag : Bool) (cats : List Nat)
      (hGoal : sl.goal = .deliver)
      (hHolder : sl.holderClaimed = true)
      (hNoGrant : sl.wrapUpGrantActive = false)
      (hDpNoGrant : (execDpOf core before.length sl).grant = false)
      (hNotDone : sl.doneCommitted = false)
      (hCol : memberColOfCore core before.length = some .working ∨
              memberColOfCore core before.length = some .review)
      (hExec : requireExecAuthor (execDpOf core before.length sl) auth true true)
      (hRec : recordResidualsStep l sl.taskID sl.groupID false noneFlag cats = some (l', cur)) :
      LabeledStep .recordOrdinary ⟨core, before ++ [sl] ++ after, l⟩ ⟨core, before ++ [sl] ++ after, l'⟩
  | recordWrapUpGrant {core : FlowCore} {before after : List MemberSlot} {sl : MemberSlot}
      {l l' : ProjectLedger} {cur : List LedgerItem}
      (auth : ExecAuth) (noneFlag : Bool) (cats : List Nat)
      (hGoal : sl.goal = .deliver)
      (hHolder : sl.holderClaimed = true)
      (hGrant : sl.wrapUpGrantActive = true)
      (hDpGrant : (execDpOf core before.length sl).grant = true)
      (hNotDone : sl.doneCommitted = false)
      (hCol : memberColOfCore core before.length = some .working ∨
              memberColOfCore core before.length = some .review)
      (hExec : requireExecAuthor (execDpOf core before.length sl) auth true true)
      (hRec : recordResidualsStep l sl.taskID sl.groupID true noneFlag cats = some (l', cur)) :
      LabeledStep .recordGrant ⟨core, before ++ [sl] ++ after, l⟩ ⟨core, before ++ [sl] ++ after, l'⟩
  | completeWrapMember {core : FlowCore} {bs as : List (Option WorkflowRecords.Wrap)}
      {before after : List MemberSlot} {sl : MemberSlot} {l l' : ProjectLedger}
      (auth : ExecAuth)
      (hCore : core = .singleBatch (.wrap (bs ++ [some .accepted] ++ as)) ∨
               core = .jointReview (.delivery (.wrap (bs ++ [some .accepted] ++ as))))
      (hIdx : bs.length = before.length)
      (hGoal : sl.goal = .deliver)
      (hHolder : sl.holderClaimed = true)
      (hNotDone : sl.doneCommitted = false)
      (hExec : requireExecAuthor (execDpOf core before.length sl) auth true true)
      (hWrap : WorkflowRecords.wrapStep .accepted .done = true)
      (hStage : stageDoneResidualsStep l sl.taskID sl.groupID sl.startedAfterActivation l.activation.isSome false sl.reviewDisps = some l') :
      LabeledStep .completeWrap ⟨core, before ++ [sl] ++ after, l⟩
        ⟨withBoard core (.wrap (bs ++ [some .done] ++ as)),
          replaceSlot before { sl with doneCommitted := true, execBound := false, wrapUpGrantActive := false } after,
          { l' with boardCards := updateMap l'.boardCards sl.taskID (some .done) }⟩
  | completeReplacement0 {core : FlowCore} {c b : Bool} {s0 s1 s2 : MemberSlot} {l l' : ProjectLedger}
      (hCore : core = .singleBatch (.replacement c false b) ∨
               core = .jointReview (.delivery (.replacement c false b)))
      (hGoal : s0.goal = .deliver)
      (hHolder : s0.holderClaimed = true)
      (hNotDone : s0.doneCommitted = false)
      (hOk : GroupDeliveryHandoff.memberCompleted c true = true)
      (hStage : stageDoneResidualsStep l s0.taskID s0.groupID s0.startedAfterActivation l.activation.isSome false s0.reviewDisps = some l') :
      LabeledStep .completeRepl0 ⟨core, [s0, s1, s2], l⟩
        ⟨withBoard core (.replacement c true b),
          [{ s0 with doneCommitted := true, execBound := false, wrapUpGrantActive := false }, s1, s2],
          { l' with boardCards := updateMap l'.boardCards s0.taskID (some .done) }⟩
  | completeReplacement1 {core : FlowCore} {c a : Bool} {s0 s1 s2 : MemberSlot} {l l' : ProjectLedger}
      (hCore : core = .singleBatch (.replacement c a false) ∨
               core = .jointReview (.delivery (.replacement c a false)))
      (hGoal : s1.goal = .deliver)
      (hHolder : s1.holderClaimed = true)
      (hNotDone : s1.doneCommitted = false)
      (hOk : GroupDeliveryHandoff.memberCompleted c false = true)
      (hStage : stageDoneResidualsStep l s1.taskID s1.groupID s1.startedAfterActivation l.activation.isSome false s1.reviewDisps = some l') :
      LabeledStep .completeRepl1 ⟨core, [s0, s1, s2], l⟩
        ⟨withBoard core (.replacement c a true),
          [s0, { s1 with doneCommitted := true, execBound := false, wrapUpGrantActive := false }, s2],
          { l' with boardCards := updateMap l'.boardCards s1.taskID (some .done) }⟩
  | proposeTriage {core : FlowCore} {slots : List MemberSlot} {l l' : ProjectLedger}
      {recs : List LedgerTriage} (author : String) (entries : List TriageInput)
      (hTr : triageBatchStep l 1 author "" true false false entries = some (l', recs)) :
      LabeledStep .proposeTriage ⟨core, slots, l⟩ ⟨core, slots, l'⟩
  | decideTriageHuman {core : FlowCore} {slots : List MemberSlot} {l l' : ProjectLedger}
      {recs : List LedgerTriage} (author : String) (entries : List TriageInput)
      (hTr : triageBatchStep l 2 author "" true false false entries = some (l', recs)) :
      LabeledStep .decideHuman ⟨core, slots, l⟩ ⟨core, slots, l'⟩
  | decideTriageLeader {core : FlowCore} {slots : List MemberSlot} {l l' : ProjectLedger}
      {recs : List LedgerTriage} (author decision : String) (entries : List TriageInput)
      (hTr : triageBatchStep l 3 author decision true true true entries = some (l', recs)) :
      LabeledStep .decideLeader ⟨core, slots, l⟩ ⟨core, slots, l'⟩
  | acceptProposalsHuman {core : FlowCore} {slots : List MemberSlot} {l l' : ProjectLedger}
      {recs : List LedgerTriage} (author : String) (cats : List Nat) (taskF : Option String)
      (refTaskOf : String → String) (labelValid : String → Bool)
      (hAcc : acceptProposalsStep l 2 author "" true false false cats taskF refTaskOf labelValid = some (l', recs)) :
      LabeledStep .acceptHuman ⟨core, slots, l⟩ ⟨core, slots, l'⟩
  | acceptProposalsLeader {core : FlowCore} {slots : List MemberSlot} {l l' : ProjectLedger}
      {recs : List LedgerTriage} (author decision : String) (cats : List Nat) (taskF : Option String)
      (refTaskOf : String → String) (labelValid : String → Bool)
      (hAcc : acceptProposalsStep l 3 author decision true true true cats taskF refTaskOf labelValid = some (l', recs)) :
      LabeledStep .acceptLeader ⟨core, slots, l⟩ ⟨core, slots, l'⟩
  | pruneArchived {core : FlowCore} {slots : List MemberSlot} {l : ProjectLedger} :
      LabeledStep .prune ⟨core, slots, l⟩ ⟨core, slots, pruneGroupStep l residualControlGroup⟩
  | deleteExternalTarget {core : FlowCore} {slots : List MemberSlot} {l : ProjectLedger}
      (extID : String) (hExt : extID ∉ slots.map MemberSlot.taskID) :
      LabeledStep .deleteExternal ⟨core, slots, l⟩
        ⟨core, slots, { l with boardCards := updateMap l.boardCards extID none }⟩

def UnifiedStep (s t : UnifiedState) : Prop := ∃ k, LabeledStep k s t

def NoHumanTriageStep (s t : UnifiedState) : Prop :=
  ∃ k, k.isHumanOrLeaderTriage = false ∧ LabeledStep k s t

theorem noHuman_to_unified {s t : UnifiedState} (p : WorkflowProgress.Path NoHumanTriageStep s t) :
    WorkflowProgress.Path UnifiedStep s t :=
  p.lift id (fun ⟨k, _, h⟩ => ⟨k, h⟩)

/-! ## Helper lemmas and invariant `ConsistentState` -/

theorem eq_at_idx_of_diff {α : Type} {bs1 as1 bs2 as2 : List α} {a1 a2 b1 b2 : α}
    (h1 : bs1 ++ [a1] ++ as1 = bs2 ++ [b1] ++ as2)
    (h2 : bs1 ++ [a2] ++ as1 = bs2 ++ [b2] ++ as2)
    (hDiff : a1 ≠ a2) : bs1.length = bs2.length ∧ b1 = a1 ∧ b2 = a2 := by
  by_cases hEq : bs1.length = bs2.length
  · have ha1 := congrArg (fun xs => xs[bs1.length]?) h1
    have ha2 := congrArg (fun xs => xs[bs1.length]?) h2
    simp [hEq] at ha1 ha2
    exact ⟨hEq, ha1.symm, ha2.symm⟩
  · exfalso
    have ha1 := congrArg (fun xs => xs[bs1.length]?) h1
    have ha2 := congrArg (fun xs => xs[bs1.length]?) h2
    have hL1 : (bs1 ++ [a1] ++ as1)[bs1.length]? = some a1 := by simp
    have hL2 : (bs1 ++ [a2] ++ as1)[bs1.length]? = some a2 := by simp
    rw [hL1] at ha1; rw [hL2] at ha2
    have hR : (bs2 ++ [b1] ++ as2)[bs1.length]? = (bs2 ++ [b2] ++ as2)[bs1.length]? := by
      rw [List.append_assoc, List.append_assoc, List.singleton_append, List.singleton_append]
      by_cases hLt : bs1.length < bs2.length
      · rw [List.getElem?_append_left hLt, List.getElem?_append_left hLt]
      · have hGe : bs2.length ≤ bs1.length := by omega
        rw [List.getElem?_append_right hGe, List.getElem?_append_right hGe]
        cases hSub : bs1.length - bs2.length with
        | zero => omega
        | succ d => simp
    rw [hR, ← ha2] at ha1
    exact hDiff (Option.some.inj ha1)

theorem nonTerminalBoard_goals {b b' : WorkflowProgress.Board}
    (h : NonTerminalBoardStep b b') :
    WorkflowProgress.goals b' = WorkflowProgress.goals b :=
  match h with
  | .openPlan _ _ _ => by simp [WorkflowProgress.goals]
  | .startUpload _ _ => by simp [WorkflowProgress.goals]
  | .claimUpload _ _ _ => by simp [WorkflowProgress.goals]
  | .storePart _ _ => by simp [WorkflowProgress.goals, List.append_assoc]
  | .receipts (gs := gs) _ => by
    simp only [WorkflowProgress.goals, List.map_map, Function.comp_def]
    induction gs with
    | nil => rfl
    | cons g rest ih => cases g <;> (simp only [List.map_cons, ih]; rfl)
  | .publish _ | .close _ | .seal _ | .reserve _ _ | .repeatPart _ _ _ | .expireUpload
  | .refreshUpload _ _ _ _ _ | .transport _ _ | .receiveOld | .applyReceived _
  | .takeover _ | .race _ | .replacementReceipt _ => rfl

theorem nonTerminalBoard_col {b b' : WorkflowProgress.Board}
    (h : NonTerminalBoardStep b b') (i : Nat) :
    memberColOfBoard b' i = memberColOfBoard b i :=
  match h with
  | .openPlan (xs := xs) ready _ _ => by
    simp only [memberColOfBoard]
    have hAt : xs[i]? = (xs.map WorkflowProgress.Member.goal)[i]?.map WorkflowProgress.expected := by
      conv => lhs; rw [ready]
      rw [List.getElem?_map]
    rw [hAt]
    cases (xs.map WorkflowProgress.Member.goal)[i]? with
    | none => rfl | some g => cases g <;> rfl
  | .startUpload _ _ => by simp [memberColOfBoard]
  | .claimUpload _ _ _ => by simp [memberColOfBoard]
  | .storePart _ _ => by simp [memberColOfBoard, List.append_assoc]
  | .receipts (gs := gs) _ => by
    simp only [memberColOfBoard, List.getElem?_map]
    cases gs[i]? with | none => rfl | some g => cases g <;> rfl
  | .replacementReceipt _ => by
    simp only [memberColOfBoard, WorkflowProgress.handoffRoster]
    match i with | 0 | 1 | 2 | _ + 3 => rfl
  | .publish _ | .close _ | .seal _ | .reserve _ _ | .repeatPart _ _ _ | .expireUpload
  | .refreshUpload _ _ _ _ _ | .transport _ _ | .receiveOld | .applyReceived _
  | .takeover _ | .race _ => rfl

theorem withBoard_goals (core : FlowCore) (b' : WorkflowProgress.Board) :
    (withBoard core b').goals = WorkflowProgress.goals b' := by cases core <;> rfl

theorem withBoard_col (core : FlowCore) (b' : WorkflowProgress.Board) (i : Nat) :
    memberColOfCore (withBoard core b') i = memberColOfBoard b' i := by cases core <;> rfl

theorem nextWrapSlot_goal (sl : MemberSlot) (w w' : WorkflowRecords.Wrap) :
    (nextWrapSlot sl w w').goal = sl.goal := by cases w <;> cases w' <;> rfl

theorem nextWrapSlot_taskID (sl : MemberSlot) (w w' : WorkflowRecords.Wrap) :
    (nextWrapSlot sl w w').taskID = sl.taskID := by cases w <;> cases w' <;> rfl

theorem nextWrapSlot_holder (sl : MemberSlot) (w w' : WorkflowRecords.Wrap) :
    (nextWrapSlot sl w w').holderClaimed = sl.holderClaimed := by cases w <;> cases w' <;> rfl

theorem nextWrapSlot_disps (sl : MemberSlot) (w w' : WorkflowRecords.Wrap) :
    (nextWrapSlot sl w w').reviewDisps = sl.reviewDisps := by cases w <;> cases w' <;> rfl

theorem nextWrapSlot_done (sl : MemberSlot) (w w' : WorkflowRecords.Wrap) :
    (nextWrapSlot sl w w').doneCommitted = sl.doneCommitted := by cases w <;> cases w' <;> rfl

theorem nextWrapSlot_withdraw (sl : MemberSlot) (w w' : WorkflowRecords.Wrap) :
    (nextWrapSlot sl w w').withdrawalAuth = sl.withdrawalAuth := by cases w <;> cases w' <;> rfl

theorem nextWrapSlot_cancel (sl : MemberSlot) (w w' : WorkflowRecords.Wrap) :
    (nextWrapSlot sl w w').cancelArchived = sl.cancelArchived := by cases w <;> cases w' <;> rfl

theorem labeled_step_preserves_goals {k : StepKind} {s t : UnifiedState} (h : LabeledStep k s t) :
    t.goals = s.goals ∧ t.slots.map MemberSlot.goal = s.slots.map MemberSlot.goal ∧
    t.slots.map MemberSlot.taskID = s.slots.map MemberSlot.taskID := by
  cases h with
  | stepNonTerminalBoard hLift =>
    cases hLift with | single hb | joint hb => exact ⟨nonTerminalBoard_goals hb, rfl, rfl⟩
  | stepJointPreDelivery _ hj => exact ⟨(JointReviewProgress.step_preserves_intent hj).symm, rfl, rfl⟩
  | advanceIntakeMember =>
    exact ⟨by simp [UnifiedState.goals, FlowCore.goals, WorkflowProgress.goals, WorkflowProgress.Member.goal], rfl, rfl⟩
  | archiveCancelledMember =>
    exact ⟨by simp [UnifiedState.goals, FlowCore.goals, WorkflowProgress.goals, WorkflowProgress.Member.goal],
      by simp [replaceSlot], by simp [replaceSlot]⟩
  | advanceWrapMember hCore =>
    rcases hCore with rfl | rfl <;>
      refine ⟨?_, by simp [replaceSlot, nextWrapSlot_goal], by simp [replaceSlot, nextWrapSlot_taskID]⟩ <;>
      simp only [UnifiedState.goals, FlowCore.goals, JointReviewProgress.goals, withBoard,
        WorkflowProgress.goals, List.map_append, List.map_cons, List.map_nil] <;>
      rfl
  | authorizeWrapUpGrant _ _ _ hCore | completeWrapMember _ hCore =>
    rcases hCore with rfl | rfl <;>
      refine ⟨?_, by simp [replaceSlot], by simp [replaceSlot]⟩ <;>
      simp only [UnifiedState.goals, FlowCore.goals, JointReviewProgress.goals, withBoard,
        WorkflowProgress.goals, List.map_append, List.map_cons, List.map_nil] <;>
      rfl
  | recordOrdinary | recordWrapUpGrant | proposeTriage | decideTriageHuman
  | decideTriageLeader | acceptProposalsHuman | acceptProposalsLeader
  | pruneArchived | deleteExternalTarget => exact ⟨rfl, rfl, rfl⟩
  | completeReplacement0 hCore | completeReplacement1 hCore =>
    rcases hCore with rfl | rfl <;> exact ⟨rfl, rfl, rfl⟩

theorem unified_step_preserves_goals {s t : UnifiedState} (h : UnifiedStep s t) :
    t.goals = s.goals ∧ t.slots.map MemberSlot.goal = s.slots.map MemberSlot.goal ∧
    t.slots.map MemberSlot.taskID = s.slots.map MemberSlot.taskID :=
  let ⟨_, hk⟩ := h; labeled_step_preserves_goals hk

theorem unified_path_preserves_goals {s t : UnifiedState} (p : WorkflowProgress.Path UnifiedStep s t) :
    t.goals = s.goals ∧ t.slots.map MemberSlot.goal = s.slots.map MemberSlot.goal ∧
    t.slots.map MemberSlot.taskID = s.slots.map MemberSlot.taskID := by
  induction p with
  | nil => exact ⟨rfl, rfl, rfl⟩
  | cons e _ ih =>
    have h1 := unified_step_preserves_goals e
    exact ⟨ih.1.trans h1.1, ih.2.1.trans h1.2.1, ih.2.2.trans h1.2.2⟩

def boardCoherent : WorkflowProgress.Board → Prop
  | .intake _ | .wrap _ | .received | .racing _ | .replacement .. => True
  | .uploading stored rest _ =>
    0 < (WorkflowProgress.pageGoals (stored ++ rest)).count .deliver ∧
    WorkflowProgress.Ordered (stored ++ rest)
  | .review gs _ => 0 < gs.count .deliver
  | .transfer gs s => 0 < gs.count .deliver ∧ GroupPushRecovery.Reachable s

def coreCoherent : FlowCore → Prop
  | .singleBatch b => boardCoherent b
  | .jointReview (.delivery b) => boardCoherent b
  | .jointReview _ => True

def wrapExecConsistent (core : FlowCore) (i : Nat) (sl : MemberSlot) : Prop :=
  match core with
  | .singleBatch (.wrap xs) | .jointReview (.delivery (.wrap xs)) =>
    match xs[i]? with
    | some (some .prepared) | some (some .accepted) =>
      sl.execBound = true ∧ 0 < sl.execRound ∧ 0 < sl.execEpoch
    | some (some .expired) =>
      sl.execBound = true ∧ 0 < sl.execRound ∧ 0 < sl.execEpoch ∧ sl.wrapUpGrantActive = false
    | _ => sl.execBound = false ∧ sl.wrapUpGrantActive = false
  | _ => sl.execBound = false ∧ sl.wrapUpGrantActive = false

structure ConsistentState (s : UnifiedState) : Prop where
  goalsMatch : s.slots.map MemberSlot.goal = s.core.goals
  idsUnique : (s.slots.map MemberSlot.taskID).Nodup
  coherent : coreCoherent s.core
  slotCol : ∀ i sl, s.slots[i]? = some sl → s.ledger.boardCards sl.taskID = memberColOfCore s.core i
  cardValid : ∀ sl ∈ s.slots,
    (cardOrInit s.ledger sl.taskID).taskID = sl.taskID ∧
    0 < (cardOrInit s.ledger sl.taskID).next ∧
    (cardOrInit s.ledger sl.taskID).next < uint64Limit
  doneSync : ∀ i sl, s.slots[i]? = some sl →
    (sl.doneCommitted = true ↔ memberColOfCore s.core i = some .done) ∧
    (sl.goal = .cancel → sl.doneCommitted = false)
  cancelSync : ∀ i sl, s.slots[i]? = some sl →
    (sl.goal = .deliver → sl.cancelArchived = none ∧ memberColOfCore s.core i ≠ some .archived) ∧
    (sl.goal = .cancel →
      (memberColOfCore s.core i = some .archived ↔
        ∃ ac auth, sl.cancelArchived = some ac ∧ sl.withdrawalAuth = some auth ∧
          auth.decisionRef ≠ "" ∧ ac.decisionRef = auth.decisionRef ∧
          WorkflowRecords.readsCancelled ac.record.val = true))
  execSync : ∀ i sl, s.slots[i]? = some sl → wrapExecConsistent s.core i sl
  grantSync : ∀ i sl, s.slots[i]? = some sl →
    sl.wrapUpGrantActive = true →
    sl.goal = .deliver ∧ sl.holderClaimed = true ∧ wrapGrantWindow s.core i ∧
    sl.execBound = true ∧ 0 < sl.execRound ∧ 0 < sl.execEpoch

end KanderFormal.Proofs.ResidualProgress
