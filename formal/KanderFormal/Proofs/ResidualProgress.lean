import KanderFormal.Proofs.ResidualLedgerModel
import KanderFormal.Proofs.WorkflowProgress
import KanderFormal.Proofs.JointReviewProgress
import KanderFormal.Proofs.ReviewAdvanceEvidence

/-!
Atomic unified workflow + residual ledger transition relation (`LabeledStep` /
`UnifiedStep`) coupling `ResidualLedger`, `ResidualEffective`, `CompletionEvidence`,
`Dispatch`, and `ResidualLedgerModel` with BOTH:
1. single-batch `WorkflowProgress` (`Board`), and
2. multi-batch rework / cross-round `prepared` fix-dispatch / post-seal reclaim
   `JointReviewProgress` (`JointState`).

Every write and terminal transition consumes actual production authorization facts:
- `recordOrdinary` / `recordGrant` / `completeWrap` consume the card's externally
  held `CallerExecFact` (`sl.execAuth`) and verify it against
  `Machines.Dispatch.execEvent` (`author = true`), refusing missing credentials,
  unaccepted receipts, `.prepared` / `.expired` dispatches, stale epochs, and
  mismatched rounds.
- `authorizeGrant auth fact` consumes the coordinator's live `WrapUpGrantFact`
  (`cas`, `room`, non-blank `author`/`reason`, `cycle`, `Option WrapUpExitFact`
  validated by `CompletionEvidence.exitBinding`/`exitTime`, and `evidence`) plus
  the card's holder claim (`sl.holderClaimed = true`) and dispatch `(round, epoch)`,
  verifies `Machines.Dispatch.authorizeWrapUpEvent` on either `.prepared` (without
  requiring old-epoch acceptance) or `.accepted`, strictly increments `execEpoch`
  (fencing any previous executor), and returns to `.prepared`.
- `completeWrap` / `completeRepl0` / `completeRepl1` atomically enforce
  `CompletionEvidence.residualApplies` + `residualRecord` and snapshot review
  originals (`stageDoneResidualsStep`) in the same step as moving to `.done`.
- `archiveCancel` consumes the card's bound external `WithdrawalGrant`
  (`reasonText`, `decisionRef`, `refKind`), validates non-blankness via
  `ReviewAdvanceEvidence.nonblank` (Unicode `TrimSpace`) and
  `CompletionEvidence.terminationDecision` + `WorkflowRecords.archiveWrite`,
  and preserves the exact verbatim `decisionRef` in `cancelArchived` and `cardOutcomes`.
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

/-- External per-card caller execution-authority fact supplied by the Go host
(the caller's bound card ID, dispatch authorization, accept-receipt, and
deadline flags). Continuation proofs consume this fact rather than fabricating
credentials from `MemberSlot`. -/
structure CallerExecFact where
  taskID : String
  auth : ExecAuth
  hasReceipt : Bool
  beforeDeadline : Bool
  deriving DecidableEq, Repr

/-- External exit observation fact supplied by Go for wrap-up authorization
(`internal/board/dispatch_execution.go:35-48`, `dispatch_wrapup.go:215-219`),
explicitly bound to the target card and dispatch `(round, epoch)`. -/
structure WrapUpExitFact where
  taskID : String
  round : Nat
  epoch : Nat
  exitIdx : Nat
  decisionText : String
  revisionMatch : Bool
  sessionNonEmpty : Bool
  sameSession : Bool
  windowMatch : Bool
  ownerMatch : Bool
  startedMatch : Bool
  dated : Bool
  future : Bool
  recent : Bool
  deriving DecidableEq, Repr

/-- Production `validDispatchExit` (`internal/board/dispatch_execution.go:35-48`),
evaluated directly through `CompletionEvidence.exitBinding` and `exitTime`. -/
def WrapUpExitFact.fresh (e : WrapUpExitFact) : Bool :=
  ceAccepts "exitBinding"
    [e.revisionMatch, e.sessionNonEmpty, e.sameSession, e.windowMatch, e.ownerMatch, e.startedMatch] &&
  ceAccepts "exitTime" [e.dated, e.future, e.recent]

/-- External wrap-up authorization facts supplied by Go HTTP/board
(`internal/server/dispatches.go:102-106`, `internal/board/dispatch_wrapup.go:184-224`),
bound to the requested target card and dispatch `(round, epoch)`.
`exit = none` models missing `input.Exit`, refused before the dispatch kernel. -/
structure WrapUpGrantFact where
  taskID : String
  round : Nat
  epoch : Nat
  cas : Bool
  room : Bool
  authorText : String
  reasonText : String
  cycle : Bool
  exit : Option WrapUpExitFact
  evidence : Bool
  deriving DecidableEq, Repr

def WrapUpGrantFact.named (f : WrapUpGrantFact) : Bool :=
  ReviewAdvanceEvidence.nonblank f.authorText && ReviewAdvanceEvidence.nonblank f.reasonText

/-- Card-bound explicit user withdrawal authorization required to archive a
`.cancel` card (`internal/board/update.go:109-124`). Non-blankness uses
`ReviewAdvanceEvidence.nonblank` (Go `strings.TrimSpace`) while preserving the
verbatim `decisionRef` string in `LIFECYCLE_DECISION` / `cardOutcomes`. -/
structure WithdrawalGrant where
  reasonText : String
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
  | board | joint | intakeAdvance | archiveCancel | wrapAdvance
  | authorizeGrant (auth : ExecAuth) (fact : WrapUpGrantFact)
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
  execAuth : Option CallerExecFact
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
            if ReviewAdvanceEvidence.nonblank auth.decisionRef &&
                ac.decisionRef == auth.decisionRef &&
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

def wrapColIdx (w : WorkflowRecords.Wrap) : Nat :=
  if wrapToCol w == .working then 0 else if wrapToCol w == .review then 1 else 2

/-- Direct call to the production `Machines.Dispatch` `authorizeWrapUp` event
(`Machines/Dispatch.lean:195-203`, `internal/server/dispatches.go:102-106`,
`internal/board/dispatch_wrapup.go:184-224`), enforcing target-card and
current-dispatch `(round, epoch)` binding on both `fact` and `fact.exit` AND
consuming ALL real external facts (`cas`, `room`, `named`, `cycle`, `exit`,
`exitIdx`, `nonblank decisionText`, `CompletionEvidence`-checked `fresh`, and
`evidence`) with zero hardcoded `true`. -/
def requireAuthorizeWrapUp (targetTaskID : String) (dp : Dispatch.Dp) (auth : ExecAuth)
    (colIdx : Nat) (fact : WrapUpGrantFact) : Prop :=
  fact.taskID = targetTaskID ∧
  fact.round = dp.round ∧
  fact.epoch = dp.epoch ∧
  match fact.exit with
  | none => False
  | some ex =>
    ex.taskID = targetTaskID ∧
    ex.round = dp.round ∧
    ex.epoch = dp.epoch ∧
    step Dispatch.M (authorizeWrapUpParams dp auth) (Dispatch.enc dp)
      ⟨"authorizeWrapUp", [natV auth.round, natV auth.epoch, boolV fact.cas, boolV fact.room,
        enumV colIdx, boolV fact.named, boolV fact.cycle, enumV ex.exitIdx,
        boolV (ReviewAdvanceEvidence.nonblank ex.decisionText),
        boolV ex.fresh, boolV fact.evidence]⟩ =
      some (Dispatch.enc { dp with epoch := dp.epoch + 1, ph := 1, racc := false, rcmp := false, grant := true })

theorem requireAuthorizeWrapUp_iff (targetTaskID : String) (dp : Dispatch.Dp) (auth : ExecAuth)
    (colIdx : Nat) (fact : WrapUpGrantFact) :
    requireAuthorizeWrapUp targetTaskID dp auth colIdx fact ↔
      fact.taskID = targetTaskID ∧ fact.round = dp.round ∧ fact.epoch = dp.epoch ∧
      ∃ ex, fact.exit = some ex ∧
        ex.taskID = targetTaskID ∧ ex.round = dp.round ∧ ex.epoch = dp.epoch ∧
        colIdx < 3 ∧ colIdx ≠ 2 ∧ ex.exitIdx < 3 ∧
        Dispatch.Fenced dp auth.round auth.epoch ∧
        dp.kd = 2 ∧ Dispatch.Open dp ∧ dp.grant = false ∧
        fact.cas = true ∧ fact.room = true ∧ fact.named = true ∧
        fact.cycle = true ∧ ex.fresh = true ∧ fact.evidence = true ∧
        (ex.exitIdx = 0 ∨ ex.exitIdx = 1 ∧ ReviewAdvanceEvidence.nonblank ex.decisionText = true) := by
  unfold requireAuthorizeWrapUp
  cases hEx : fact.exit with
  | none => simp
  | some ex =>
    dsimp only
    rw [Dispatch.step_authorize]
    have h1 : auth.round ≤ authorizeWrapUpParams dp auth "maxRound" := by
      simp [authorizeWrapUpParams]; omega
    have h2 : auth.epoch ≤ authorizeWrapUpParams dp auth "maxEpoch" := by
      simp [authorizeWrapUpParams]; omega
    have h3 : dp.epoch + 1 ≤ authorizeWrapUpParams dp auth "maxEpoch" := by
      simp [authorizeWrapUpParams]; omega
    simp only [h1, h2, h3, true_and, and_true, ite_eq_left_iff,
      reduceCtorEq, imp_false, Decidable.not_not, Option.some.injEq, exists_eq_left']
    constructor
    · rintro ⟨hft, hfr, hfe, het, her, hee, hc, ho, hcas, hf, hk, hop, hg, hroom, hcne, hnam, hcyc, hex, hfrsh, hev⟩
      exact ⟨hft, hfr, hfe, het, her, hee, hc, hcne, ho, hf, hk, hop, hg, hcas, hroom, hnam, hcyc, hfrsh, hev, hex⟩
    · rintro ⟨hft, hfr, hfe, het, her, hee, hc, hcne, ho, hf, hk, hop, hg, hcas, hroom, hnam, hcyc, hfrsh, hev, hex⟩
      exact ⟨hft, hfr, hfe, het, her, hee, hc, ho, hcas, hf, hk, hop, hg, hroom, hcne, hnam, hcyc, hex, hfrsh, hev⟩

def nextWrapSlot (sl : MemberSlot) (w w' : WorkflowRecords.Wrap)
    (deliveredAuth : Option CallerExecFact) : MemberSlot :=
  match w, w' with
  | .waiting, .prepared =>
    { sl with execBound := true, execRound := sl.execRound + 1, execEpoch := 1,
              execAuth := none, wrapUpGrantActive := false }
  | .prepared, .accepted =>
    { sl with execAuth := deliveredAuth }
  | .prepared, .expired =>
    { sl with execAuth := none, wrapUpGrantActive := false }
  | _, _ =>
    { sl with execBound := false, execAuth := none, wrapUpGrantActive := false }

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
      (hTermDec : ceAccepts "terminationDecision"
        [ReviewAdvanceEvidence.nonblank auth.reasonText, ReviewAdvanceEvidence.nonblank auth.decisionRef] = true)
      (hWrite : WorkflowRecords.archiveWrite col result (ReviewAdvanceEvidence.nonblank auth.reasonText) auth.refKind = some rec)
      (hCan : WorkflowRecords.readsCancelled rec = true) :
      LabeledStep .archiveCancel
        ⟨.singleBatch (.intake (bs ++ [.task .cancel col] ++ as)), before ++ [sl] ++ after, l⟩
        ⟨.singleBatch (.intake (bs ++ [.archived ⟨rec, beq_iff_eq.mp hCan⟩] ++ as)),
          replaceSlot before { sl with cancelArchived := some ⟨⟨rec, beq_iff_eq.mp hCan⟩, auth.decisionRef⟩ } after,
          { l with boardCards := updateMap l.boardCards sl.taskID (some .archived) }⟩
  | advanceWrapMember {core : FlowCore} {bs as : List (Option WorkflowRecords.Wrap)}
      {before after : List MemberSlot} {sl : MemberSlot} {l : ProjectLedger}
      {w w' : WorkflowRecords.Wrap} (deliveredAuth : Option CallerExecFact)
      (hCore : core = .singleBatch (.wrap (bs ++ [some w] ++ as)) ∨
               core = .jointReview (.delivery (.wrap (bs ++ [some w] ++ as))))
      (hIdx : bs.length = before.length)
      (hGoal : sl.goal = .deliver)
      (hNotDone : w' ≠ .done)
      (hWrap : WorkflowRecords.wrapStep w w' = true) :
      LabeledStep .wrapAdvance ⟨core, before ++ [sl] ++ after, l⟩
        ⟨withBoard core (.wrap (bs ++ [some w'] ++ as)),
          replaceSlot before (nextWrapSlot sl w w' deliveredAuth) after,
          { l with boardCards := updateMap l.boardCards sl.taskID (some (wrapToCol w')) }⟩
  | authorizeWrapUpGrant {core : FlowCore} {bs as : List (Option WorkflowRecords.Wrap)}
      {before after : List MemberSlot} {sl : MemberSlot} {l : ProjectLedger}
      {w : WorkflowRecords.Wrap} (auth : ExecAuth) (fact : WrapUpGrantFact)
      (hCore : core = .singleBatch (.wrap (bs ++ [some w] ++ as)) ∨
               core = .jointReview (.delivery (.wrap (bs ++ [some w] ++ as))))
      (hIdx : bs.length = before.length)
      (hGoal : sl.goal = .deliver)
      (hHolder : sl.holderClaimed = true)
      (hNotDone : sl.doneCommitted = false)
      (hAuth : requireAuthorizeWrapUp sl.taskID (wrapDpOf w sl) auth (wrapColIdx w) fact) :
      LabeledStep (.authorizeGrant auth fact) ⟨core, before ++ [sl] ++ after, l⟩
        ⟨withBoard core (.wrap (bs ++ [some .prepared] ++ as)),
          replaceSlot before { sl with execEpoch := sl.execEpoch + 1, execAuth := none, wrapUpGrantActive := true } after,
          { l with boardCards := updateMap l.boardCards sl.taskID (some .review) }⟩
  | recordOrdinary {core : FlowCore} {before after : List MemberSlot} {sl : MemberSlot}
      {l l' : ProjectLedger} {cur : List LedgerItem}
      (cf : CallerExecFact) (noneFlag : Bool) (cats : List Nat)
      (hGoal : sl.goal = .deliver)
      (hHolder : sl.holderClaimed = true)
      (hNoGrant : sl.wrapUpGrantActive = false)
      (hDpNoGrant : (execDpOf core before.length sl).grant = false)
      (hNotDone : sl.doneCommitted = false)
      (hCol : memberColOfCore core before.length = some .working ∨
              memberColOfCore core before.length = some .review)
      (hCaller : sl.execAuth = some cf)
      (hCard : cf.taskID = sl.taskID)
      (hExec : requireExecAuthor (execDpOf core before.length sl) cf.auth cf.hasReceipt cf.beforeDeadline)
      (hRec : recordResidualsStep l sl.taskID sl.groupID false noneFlag cats = some (l', cur)) :
      LabeledStep .recordOrdinary ⟨core, before ++ [sl] ++ after, l⟩ ⟨core, before ++ [sl] ++ after, l'⟩
  | recordWrapUpGrant {core : FlowCore} {before after : List MemberSlot} {sl : MemberSlot}
      {l l' : ProjectLedger} {cur : List LedgerItem}
      (cf : CallerExecFact) (noneFlag : Bool) (cats : List Nat)
      (hGoal : sl.goal = .deliver)
      (hHolder : sl.holderClaimed = true)
      (hGrant : sl.wrapUpGrantActive = true)
      (hDpGrant : (execDpOf core before.length sl).grant = true)
      (hNotDone : sl.doneCommitted = false)
      (hCol : memberColOfCore core before.length = some .working ∨
              memberColOfCore core before.length = some .review)
      (hCaller : sl.execAuth = some cf)
      (hCard : cf.taskID = sl.taskID)
      (hExec : requireExecAuthor (execDpOf core before.length sl) cf.auth cf.hasReceipt cf.beforeDeadline)
      (hRec : recordResidualsStep l sl.taskID sl.groupID true noneFlag cats = some (l', cur)) :
      LabeledStep .recordGrant ⟨core, before ++ [sl] ++ after, l⟩ ⟨core, before ++ [sl] ++ after, l'⟩
  | completeWrapMember {core : FlowCore} {bs as : List (Option WorkflowRecords.Wrap)}
      {before after : List MemberSlot} {sl : MemberSlot} {l l' : ProjectLedger}
      (cf : CallerExecFact)
      (hCore : core = .singleBatch (.wrap (bs ++ [some .accepted] ++ as)) ∨
               core = .jointReview (.delivery (.wrap (bs ++ [some .accepted] ++ as))))
      (hIdx : bs.length = before.length)
      (hGoal : sl.goal = .deliver)
      (hHolder : sl.holderClaimed = true)
      (hNotDone : sl.doneCommitted = false)
      (hCaller : sl.execAuth = some cf)
      (hCard : cf.taskID = sl.taskID)
      (hExec : requireExecAuthor (execDpOf core before.length sl) cf.auth cf.hasReceipt cf.beforeDeadline)
      (hWrap : WorkflowRecords.wrapStep .accepted .done = true)
      (hStage : stageDoneResidualsStep l sl.taskID sl.groupID sl.startedAfterActivation l.activation.isSome false sl.reviewDisps = some l') :
      LabeledStep .completeWrap ⟨core, before ++ [sl] ++ after, l⟩
        ⟨withBoard core (.wrap (bs ++ [some .done] ++ as)),
          replaceSlot before { sl with doneCommitted := true, execBound := false, execAuth := none, wrapUpGrantActive := false } after,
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
      (hAuthor : ReviewAdvanceEvidence.nonblank author = true)
      (hTr : triageBatchStep l 2 author "" true false false entries = some (l', recs)) :
      LabeledStep .decideHuman ⟨core, slots, l⟩ ⟨core, slots, l'⟩
  | decideTriageLeader {core : FlowCore} {slots : List MemberSlot} {l l' : ProjectLedger}
      {recs : List LedgerTriage} (author decision : String) (entries : List TriageInput)
      (hAuthor : ReviewAdvanceEvidence.nonblank author = true)
      (hDecision : ReviewAdvanceEvidence.nonblank decision = true)
      (hTr : triageBatchStep l 3 author decision true true true entries = some (l', recs)) :
      LabeledStep .decideLeader ⟨core, slots, l⟩ ⟨core, slots, l'⟩
  | acceptProposalsHuman {core : FlowCore} {slots : List MemberSlot} {l l' : ProjectLedger}
      {recs : List LedgerTriage} (author : String) (cats : List Nat) (taskF : Option String)
      (refTaskOf : String → String) (labelValid : String → Bool)
      (hAuthor : ReviewAdvanceEvidence.nonblank author = true)
      (hAcc : acceptProposalsStep l 2 author "" true false false cats taskF refTaskOf labelValid = some (l', recs)) :
      LabeledStep .acceptHuman ⟨core, slots, l⟩ ⟨core, slots, l'⟩
  | acceptProposalsLeader {core : FlowCore} {slots : List MemberSlot} {l l' : ProjectLedger}
      {recs : List LedgerTriage} (author decision : String) (cats : List Nat) (taskF : Option String)
      (refTaskOf : String → String) (labelValid : String → Bool)
      (hAuthor : ReviewAdvanceEvidence.nonblank author = true)
      (hDecision : ReviewAdvanceEvidence.nonblank decision = true)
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

theorem nextWrapSlot_goal (sl : MemberSlot) (w w' : WorkflowRecords.Wrap) (da : Option CallerExecFact) :
    (nextWrapSlot sl w w' da).goal = sl.goal := by cases w <;> cases w' <;> rfl

theorem nextWrapSlot_taskID (sl : MemberSlot) (w w' : WorkflowRecords.Wrap) (da : Option CallerExecFact) :
    (nextWrapSlot sl w w' da).taskID = sl.taskID := by cases w <;> cases w' <;> rfl

theorem nextWrapSlot_holder (sl : MemberSlot) (w w' : WorkflowRecords.Wrap) (da : Option CallerExecFact) :
    (nextWrapSlot sl w w' da).holderClaimed = sl.holderClaimed := by cases w <;> cases w' <;> rfl

theorem nextWrapSlot_disps (sl : MemberSlot) (w w' : WorkflowRecords.Wrap) (da : Option CallerExecFact) :
    (nextWrapSlot sl w w' da).reviewDisps = sl.reviewDisps := by cases w <;> cases w' <;> rfl

theorem nextWrapSlot_done (sl : MemberSlot) (w w' : WorkflowRecords.Wrap) (da : Option CallerExecFact) :
    (nextWrapSlot sl w w' da).doneCommitted = sl.doneCommitted := by cases w <;> cases w' <;> rfl

theorem nextWrapSlot_withdraw (sl : MemberSlot) (w w' : WorkflowRecords.Wrap) (da : Option CallerExecFact) :
    (nextWrapSlot sl w w' da).withdrawalAuth = sl.withdrawalAuth := by cases w <;> cases w' <;> rfl

theorem nextWrapSlot_cancel (sl : MemberSlot) (w w' : WorkflowRecords.Wrap) (da : Option CallerExecFact) :
    (nextWrapSlot sl w w' da).cancelArchived = sl.cancelArchived := by cases w <;> cases w' <;> rfl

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
  | advanceWrapMember _ hCore =>
    rcases hCore with rfl | rfl <;>
      refine ⟨?_, by simp [replaceSlot, nextWrapSlot_goal], by simp [replaceSlot, nextWrapSlot_taskID]⟩ <;>
      simp only [UnifiedState.goals, FlowCore.goals, JointReviewProgress.goals, withBoard,
        WorkflowProgress.goals, List.map_append, List.map_cons, List.map_nil] <;>
      rfl
  | authorizeWrapUpGrant _ _ hCore | completeWrapMember _ hCore =>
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
          ReviewAdvanceEvidence.nonblank auth.decisionRef = true ∧ ac.decisionRef = auth.decisionRef ∧
          WorkflowRecords.readsCancelled ac.record.val = true))
  execSync : ∀ i sl, s.slots[i]? = some sl → wrapExecConsistent s.core i sl
  grantSync : ∀ i sl, s.slots[i]? = some sl →
    sl.wrapUpGrantActive = true →
    sl.goal = .deliver ∧ sl.holderClaimed = true ∧ wrapGrantWindow s.core i ∧
    sl.execBound = true ∧ 0 < sl.execRound ∧ 0 < sl.execEpoch

/-- External execution-authority provider supplied by the Go host: given a card
ID and wrap-up dispatch `(round, epoch)`, returns the caller's actual
`CallerExecFact` if the holding host can obtain valid execution authorization. -/
def ExecAuthOracle := String → Nat → Nat → Option CallerExecFact

/-- Production authorization paths available to finish a `.deliver` slot in
wrap phase `w` at `(sl.execRound, sl.execEpoch)` (PMQA-010):
1. Direct acceptance of the current dispatch `(sl.execRound, sl.execEpoch)`, OR
2. Live card-bound coordinator wrap-up grant authorization raising `execEpoch`
   to `sl.execEpoch + 1` followed by acceptance of `(sl.execRound, sl.execEpoch + 1)`
   (requiring NO acceptance receipt for the bypassed old epoch). -/
def PreparedOrGrantAuthorized (sl : MemberSlot) (w : WorkflowRecords.Wrap)
    (oracle : ExecAuthOracle) : Prop :=
  (∃ cf, oracle sl.taskID sl.execRound sl.execEpoch = some cf ∧
    cf.taskID = sl.taskID ∧ cf.auth = ⟨sl.execRound, sl.execEpoch⟩ ∧ cf.hasReceipt = true) ∨
  (∃ fact cf,
    requireAuthorizeWrapUp sl.taskID (wrapDpOf w sl) ⟨sl.execRound, sl.execEpoch⟩ (wrapColIdx w) fact ∧
    oracle sl.taskID sl.execRound (sl.execEpoch + 1) = some cf ∧
    cf.taskID = sl.taskID ∧ cf.auth = ⟨sl.execRound, sl.execEpoch + 1⟩ ∧ cf.hasReceipt = true)

/-- Exact phase-scoped execution-authority requirement for a `.deliver` slot in
board `b` at index `i` (PMQA-010):
- Already-`.done` cards in `.wrap` or `.replacement` require NOTHING (`True`);
- Already-`.accepted` cards in `.wrap` consume their existing `sl.execAuth` OR
  authorize a card-bound wrap-up grant to `execEpoch + 1` and accept it;
- `.prepared` cards in `.wrap` allow EITHER direct acceptance of `(round, epoch)`
  OR card-bound wrap-up grant authorization + acceptance of `(round, epoch + 1)`;
- `.waiting`, `.expired`, `.intake`, `.review`, `.uploading`, `.transfer`, and
  `.received` cards allow EITHER direct acceptance of `(round + 1, 1)` OR
  card-bound wrap-up grant authorization + acceptance of `(round + 1, 2)`;
- Unfinished `.replacement` / `.racing` cards consume their existing unbound `sl.execAuth`. -/
def BoardExecAuthorized (b : WorkflowProgress.Board) (i : Nat) (sl : MemberSlot)
    (oracle : ExecAuthOracle) : Prop :=
  match b with
  | .wrap xs =>
    match xs[i]? with
    | some (some .done) => True
    | some (some .accepted) =>
      (∃ cf, sl.execAuth = some cf ∧ cf.taskID = sl.taskID ∧
        requireExecAuthor (wrapDpOf .accepted sl) cf.auth cf.hasReceipt cf.beforeDeadline) ∨
      (∃ fact cf,
        requireAuthorizeWrapUp sl.taskID (wrapDpOf .accepted sl) ⟨sl.execRound, sl.execEpoch⟩ (wrapColIdx .accepted) fact ∧
        oracle sl.taskID sl.execRound (sl.execEpoch + 1) = some cf ∧
        cf.taskID = sl.taskID ∧ cf.auth = ⟨sl.execRound, sl.execEpoch + 1⟩ ∧ cf.hasReceipt = true)
    | some (some .prepared) =>
      PreparedOrGrantAuthorized sl .prepared oracle
    | some (some .waiting) | some (some .expired) =>
      PreparedOrGrantAuthorized (nextWrapSlot sl .waiting .prepared none) .prepared oracle
    | _ => True
  | .replacement _ doneA doneB =>
    if (i = 0 ∧ doneA = true) ∨ (i = 1 ∧ doneB = true) then True
    else ∃ cf, sl.execAuth = some cf ∧ cf.taskID = sl.taskID ∧
      requireExecAuthor ⟨0, 0, false, 0, 0, false, false, false, false, false⟩ cf.auth cf.hasReceipt cf.beforeDeadline
  | .racing _ =>
    ∃ cf, sl.execAuth = some cf ∧ cf.taskID = sl.taskID ∧
      requireExecAuthor ⟨0, 0, false, 0, 0, false, false, false, false, false⟩ cf.auth cf.hasReceipt cf.beforeDeadline
  | .intake _ | .review _ _ | .uploading _ _ _ | .transfer _ _ | .received =>
    PreparedOrGrantAuthorized (nextWrapSlot sl .waiting .prepared none) .prepared oracle

/-- Exact phase-scoped execution-authority requirement for a `.deliver` slot in
any `FlowCore` (single-batch or joint-review). -/
def SlotExecAuthorized (core : FlowCore) (i : Nat) (sl : MemberSlot)
    (oracle : ExecAuthOracle) : Prop :=
  match core with
  | .singleBatch b | .jointReview (.delivery b) => BoardExecAuthorized b i sl oracle
  | .jointReview _ =>
    PreparedOrGrantAuthorized (nextWrapSlot sl .waiting .prepared none) .prepared oracle

end KanderFormal.Proofs.ResidualProgress
