import KanderFormal.Proofs.ResidualLedgerModel
import KanderFormal.Proofs.WorkflowProgress
import KanderFormal.Proofs.JointReviewProgress

/-!
Atomic unified workflow + residual ledger transition relation (`LabeledStep` /
`UnifiedStep`) coupling `ResidualLedger`, `ResidualEffective`, `CompletionEvidence`,
and `ResidualLedgerModel` with BOTH:
1. single-batch `WorkflowProgress` (`Board`), and
2. multi-batch rework / cross-round `prepared` fix-dispatch / post-seal reclaim
   `JointReviewProgress` (`JointState`).

Every terminal transition is atomic with its production gate:
- `completeWrap`, `completeRepl0`, `completeRepl1` atomically check active holder
  authority (`holderClaimed = true`), `CompletionEvidence.residualApplies` +
  `residualRecord`, and review-original snapshotting (`stageDoneResidualsStep`)
  in the same step as the underlying card transition to `.done`.
- `recordOrdinary` / `recordGrant` require `holderClaimed = true`, actual
  `working` or `review` column (`memberColOfCore`), and (for `recordGrant`) an
  active wrap-up grant authorized inside `.wrap` (`authorizeGrant`).
- `archiveCancel` takes explicit external `(result, reason, ref)` checked by
  `WorkflowRecords.archiveWrite` and `readsCancelled`, refusing `.missing`,
  `.different`, non-`.cancelled`, and `.deliver` slots.
-/
namespace KanderFormal.Proofs.ResidualProgress

open KanderFormal ResidualLedger ResidualEffective CompletionEvidence ResidualLedgerModel
open WorkflowProgress WorkflowRecords JointReviewProgress

inductive CardTerminal where
  | done
  | archivedCancelled (record : WorkflowRecords.Cancellation)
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
  wrapUpGrantActive : Bool
  doneCommitted : Bool
  cancelArchived : Option WorkflowRecords.Cancellation
  deriving DecidableEq, Repr

def expectedTerminal : WorkflowProgress.Goal → CardTerminal
  | .deliver => .done
  | .cancel => .archivedCancelled WorkflowRecords.authorized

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
          match sl.cancelArchived with
          | some c => if WorkflowRecords.readsCancelled c.val then some (.archivedCancelled c) else none
          | none => none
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
      (result : WorkflowRecords.Result) (reason : Bool) (ref : WorkflowRecords.Reference)
      (rec : WorkflowRecords.ArchiveRecord)
      (hIdx : bs.length = before.length)
      (hGoal : sl.goal = .cancel)
      (hWrite : WorkflowRecords.archiveWrite col result reason ref = some rec)
      (hCan : WorkflowRecords.readsCancelled rec = true) :
      LabeledStep .archiveCancel
        ⟨.singleBatch (.intake (bs ++ [.task .cancel col] ++ as)), before ++ [sl] ++ after, l⟩
        ⟨.singleBatch (.intake (bs ++ [.archived ⟨rec, beq_iff_eq.mp hCan⟩] ++ as)),
          replaceSlot before { sl with cancelArchived := some ⟨rec, beq_iff_eq.mp hCan⟩ } after,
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
          replaceSlot before
            { sl with wrapUpGrantActive :=
                if w' == .prepared || w' == .accepted then sl.wrapUpGrantActive else false } after,
          { l with boardCards := updateMap l.boardCards sl.taskID (some (wrapToCol w')) }⟩
  | authorizeWrapUpGrant {core : FlowCore} {before after : List MemberSlot}
      {sl : MemberSlot} {l : ProjectLedger}
      (hWindow : wrapGrantWindow core before.length)
      (hGoal : sl.goal = .deliver)
      (hHolder : sl.holderClaimed = true)
      (hNotDone : sl.doneCommitted = false)
      (hNoGrant : sl.wrapUpGrantActive = false) :
      LabeledStep .authorizeGrant ⟨core, before ++ [sl] ++ after, l⟩
        ⟨core, replaceSlot before { sl with wrapUpGrantActive := true } after, l⟩
  | recordOrdinary {core : FlowCore} {before after : List MemberSlot} {sl : MemberSlot}
      {l l' : ProjectLedger} {cur : List LedgerItem}
      (noneFlag : Bool) (cats : List Nat)
      (hGoal : sl.goal = .deliver)
      (hHolder : sl.holderClaimed = true)
      (hNoGrant : sl.wrapUpGrantActive = false)
      (hNotDone : sl.doneCommitted = false)
      (hCol : memberColOfCore core before.length = some .working ∨
              memberColOfCore core before.length = some .review)
      (hRec : recordResidualsStep l sl.taskID sl.groupID false noneFlag cats = some (l', cur)) :
      LabeledStep .recordOrdinary ⟨core, before ++ [sl] ++ after, l⟩ ⟨core, before ++ [sl] ++ after, l'⟩
  | recordWrapUpGrant {core : FlowCore} {before after : List MemberSlot} {sl : MemberSlot}
      {l l' : ProjectLedger} {cur : List LedgerItem}
      (noneFlag : Bool) (cats : List Nat)
      (hGoal : sl.goal = .deliver)
      (hHolder : sl.holderClaimed = true)
      (hGrant : sl.wrapUpGrantActive = true)
      (hNotDone : sl.doneCommitted = false)
      (hCol : memberColOfCore core before.length = some .working ∨
              memberColOfCore core before.length = some .review)
      (hRec : recordResidualsStep l sl.taskID sl.groupID true noneFlag cats = some (l', cur)) :
      LabeledStep .recordGrant ⟨core, before ++ [sl] ++ after, l⟩ ⟨core, before ++ [sl] ++ after, l'⟩
  | completeWrapMember {core : FlowCore} {bs as : List (Option WorkflowRecords.Wrap)}
      {before after : List MemberSlot} {sl : MemberSlot} {l l' : ProjectLedger}
      (hCore : core = .singleBatch (.wrap (bs ++ [some .accepted] ++ as)) ∨
               core = .jointReview (.delivery (.wrap (bs ++ [some .accepted] ++ as))))
      (hIdx : bs.length = before.length)
      (hGoal : sl.goal = .deliver)
      (hHolder : sl.holderClaimed = true)
      (hNotDone : sl.doneCommitted = false)
      (hWrap : WorkflowRecords.wrapStep .accepted .done = true)
      (hStage : stageDoneResidualsStep l sl.taskID sl.groupID sl.startedAfterActivation l.activation.isSome false sl.reviewDisps = some l') :
      LabeledStep .completeWrap ⟨core, before ++ [sl] ++ after, l⟩
        ⟨withBoard core (.wrap (bs ++ [some .done] ++ as)),
          replaceSlot before { sl with doneCommitted := true, wrapUpGrantActive := false } after,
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
          [{ s0 with doneCommitted := true, wrapUpGrantActive := false }, s1, s2],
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
          [s0, { s1 with doneCommitted := true, wrapUpGrantActive := false }, s2],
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

private theorem eq_at_idx_of_diff {α : Type} {bs1 as1 bs2 as2 : List α} {a1 a2 b1 b2 : α}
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
  | advanceWrapMember hCore | completeWrapMember hCore =>
    rcases hCore with rfl | rfl <;>
      refine ⟨?_, by simp [replaceSlot], by simp [replaceSlot]⟩ <;>
      simp only [UnifiedState.goals, FlowCore.goals, JointReviewProgress.goals, withBoard,
        WorkflowProgress.goals, List.map_append, List.map_cons, List.map_nil] <;>
      rfl
  | authorizeWrapUpGrant => exact ⟨rfl, by simp [replaceSlot], by simp [replaceSlot]⟩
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
        ∃ c, sl.cancelArchived = some c ∧ WorkflowRecords.readsCancelled c.val = true))
  grantSync : ∀ i sl, s.slots[i]? = some sl →
    sl.wrapUpGrantActive = true →
    sl.goal = .deliver ∧ sl.holderClaimed = true ∧ wrapGrantWindow s.core i

/-! ## Transition-level safety & refusal theorems (PMQA-001) -/

/-- Missing residual record blocks `move done` atomically: NO `UnifiedStep` can
move a `.wrap` card from `some .accepted` to `some .done` when the ledger is
active, the card started after activation, and `recorded = false`. -/
theorem missing_record_blocks_wrap_done_step
    (core : FlowCore) (bs as : List (Option WorkflowRecords.Wrap))
    (before after : List MemberSlot) (sl : MemberSlot) (l : ProjectLedger)
    (hCore : core = .singleBatch (.wrap (bs ++ [some .accepted] ++ as)) ∨
             core = .jointReview (.delivery (.wrap (bs ++ [some .accepted] ++ as))))
    (hIdx : bs.length = before.length)
    (hAct : l.activation.isSome = true)
    (hAfter : sl.startedAfterActivation = true)
    (hUnrec : match l.cards sl.taskID with | some c => c.recorded = false | none => True) :
    ∀ slots' l',
      ¬ UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩
          ⟨withBoard core (.wrap (bs ++ [some .done] ++ as)), slots', l'⟩ := by
  rintro slots' l' ⟨k, hStep⟩
  generalize hU1 : (⟨core, before ++ [sl] ++ after, l⟩ : UnifiedState) = u1 at hStep
  generalize hU2 : (⟨withBoard core (.wrap (bs ++ [some .done] ++ as)), slots', l'⟩ : UnifiedState) = u2 at hStep
  have hDiff : core ≠ withBoard core (.wrap (bs ++ [some .done] ++ as)) := by
    intro hEq
    rcases hCore with rfl | rfl
    · simp only [withBoard, FlowCore.singleBatch.injEq, WorkflowProgress.Board.wrap.injEq] at hEq
      have hAt := congrArg (fun xs => xs[bs.length]?) hEq; simp at hAt
    · simp only [withBoard, FlowCore.jointReview.injEq, JointReviewProgress.JointState.delivery.injEq,
        WorkflowProgress.Board.wrap.injEq] at hEq
      have hAt := congrArg (fun xs => xs[bs.length]?) hEq; simp at hAt
  match hStep with
  | .stepNonTerminalBoard hLift =>
    have hc1 : core = _ := congrArg UnifiedState.core hU1
    cases hLift with
    | single hb | joint hb =>
      rcases hCore with h | h <;> (rw [h] at hc1; cases hc1; try cases hb)
  | .stepJointPreDelivery hPre _ =>
    have hc1 : core = _ := congrArg UnifiedState.core hU1
    rcases hCore with h | h
    · rw [h] at hc1; cases hc1
    · rw [h] at hc1; injection hc1 with hj; exact hPre _ hj.symm
  | .advanceIntakeMember .. | .archiveCancelledMember .. =>
    have hc1 : core = _ := congrArg UnifiedState.core hU1
    rcases hCore with h | h <;> (rw [h] at hc1; cases hc1)
  | .advanceWrapMember hCoreS _ _ hNotDone _ =>
    have hc1 := congrArg UnifiedState.core hU1
    have hc2 := congrArg UnifiedState.core hU2
    rcases hCore with rfl | rfl <;> rcases hCoreS with rfl | rfl
    · simp only [withBoard, FlowCore.singleBatch.injEq, WorkflowProgress.Board.wrap.injEq] at hc1 hc2
      have hE := eq_at_idx_of_diff hc1 hc2 (by decide)
      exact hNotDone (Option.some.inj hE.2.2)
    · cases hc1
    · cases hc1
    · simp only [withBoard, FlowCore.jointReview.injEq, JointReviewProgress.JointState.delivery.injEq,
        WorkflowProgress.Board.wrap.injEq] at hc1 hc2
      have hE := eq_at_idx_of_diff hc1 hc2 (by decide)
      exact hNotDone (Option.some.inj hE.2.2)
  | .authorizeWrapUpGrant .. | .recordOrdinary .. | .recordWrapUpGrant .. | .proposeTriage ..
  | .decideTriageHuman .. | .decideTriageLeader .. | .acceptProposalsHuman ..
  | .acceptProposalsLeader .. | .pruneArchived | .deleteExternalTarget .. =>
    exact hDiff ((congrArg UnifiedState.core hU1).trans (congrArg UnifiedState.core hU2).symm)
  | .completeWrapMember (bs := bsS) (before := beforeS) (sl := slS) hCoreS hIdxS _ _ _ _ hStage =>
    have hc1 := congrArg UnifiedState.core hU1
    have hc2 := congrArg UnifiedState.core hU2
    have hSlots := congrArg UnifiedState.slots hU1
    have hLed := congrArg UnifiedState.ledger hU1
    subst hLed
    have hLen : bsS.length = bs.length := by
      rcases hCore with rfl | rfl <;> rcases hCoreS with rfl | rfl
      · simp only [withBoard, FlowCore.singleBatch.injEq, WorkflowProgress.Board.wrap.injEq] at hc1 hc2
        exact (eq_at_idx_of_diff hc1 hc2 (by decide)).1.symm
      · cases hc1
      · cases hc1
      · simp only [withBoard, FlowCore.jointReview.injEq, JointReviewProgress.JointState.delivery.injEq,
          WorkflowProgress.Board.wrap.injEq] at hc1 hc2
        exact (eq_at_idx_of_diff hc1 hc2 (by decide)).1.symm
    have hAt := congrArg (fun xs => xs[before.length]?) hSlots
    have hIdxEq : beforeS.length = before.length := by omega
    simp [← hIdxEq] at hAt
    subst hAt
    rw [hAfter, hAct] at hStage
    rw [done_gate_requires_record_when_active l sl.taskID sl.groupID sl.reviewDisps hUnrec] at hStage
    cases hStage
  | .completeReplacement0 hCoreS .. | .completeReplacement1 hCoreS .. =>
    have hc1 := congrArg UnifiedState.core hU1
    rcases hCore with rfl | rfl <;> rcases hCoreS with rfl | rfl <;> cases hc1

/-- Wrap-up grant authorization cannot fire outside the `.wrap` (`prepared`/`accepted`)
window. -/
theorem wrapup_grant_requires_wrap_window
    (core : FlowCore) (before after : List MemberSlot) (sl : MemberSlot) (l : ProjectLedger)
    (hNoWindow : ¬ wrapGrantWindow core before.length) :
    ¬ ∃ sl' : MemberSlot, sl'.wrapUpGrantActive = true ∧ sl.wrapUpGrantActive = false ∧
      UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩
        ⟨core, replaceSlot before sl' after, l⟩ := by
  rintro ⟨sl', hTrue, hFalse, k, hStep⟩
  generalize hU1 : (⟨core, before ++ [sl] ++ after, l⟩ : UnifiedState) = u1 at hStep
  generalize hU2 : (⟨core, replaceSlot before sl' after, l⟩ : UnifiedState) = u2 at hStep
  have hDiffSlot : sl ≠ sl' := fun h => by rw [h, hTrue] at hFalse; cases hFalse
  match hStep with
  | .authorizeWrapUpGrant hWin _ _ _ _ =>
    have hc1 : core = _ := congrArg UnifiedState.core hU1; subst hc1
    have hS1 := congrArg UnifiedState.slots hU1
    have hS2 := congrArg UnifiedState.slots hU2
    have hE := eq_at_idx_of_diff hS1 hS2 hDiffSlot
    rw [← hE.1] at hWin
    exact hNoWindow hWin
  | .stepNonTerminalBoard _ | .stepJointPreDelivery _ _ | .advanceIntakeMember ..
  | .recordOrdinary .. | .recordWrapUpGrant .. | .proposeTriage .. | .decideTriageHuman ..
  | .decideTriageLeader .. | .acceptProposalsHuman .. | .acceptProposalsLeader ..
  | .pruneArchived | .deleteExternalTarget .. =>
    have hEq := (congrArg UnifiedState.slots hU1).trans (congrArg UnifiedState.slots hU2).symm
    have hAt := congrArg (fun xs => xs[before.length]?) hEq
    simp [replaceSlot] at hAt; exact hDiffSlot hAt
  | .archiveCancelledMember (bs := bsS) .. =>
    have hc1 : core = _ := congrArg UnifiedState.core hU1
    have hc2 : core = _ := congrArg UnifiedState.core hU2
    have hEq := hc1.symm.trans hc2
    simp only [FlowCore.singleBatch.injEq, WorkflowProgress.Board.intake.injEq] at hEq
    have hAt := congrArg (fun xs => xs[bsS.length]?) hEq; simp at hAt
  | .advanceWrapMember (bs := bsS) (w := wS) (w' := w'S) hCoreS _ _ _ hWrap =>
    have hc1 : core = _ := congrArg UnifiedState.core hU1
    have hc2 : core = _ := congrArg UnifiedState.core hU2
    have hEq := hc1.symm.trans hc2
    rcases hCoreS with rfl | rfl
    · simp only [withBoard, FlowCore.singleBatch.injEq, WorkflowProgress.Board.wrap.injEq] at hEq
      have hAt := congrArg (fun xs => xs[bsS.length]?) hEq
      simp only [List.append_assoc, List.getElem?_append_right (Nat.le_refl _),
        Nat.sub_self, List.singleton_append, List.getElem?_cons_zero, Option.some.injEq] at hAt
      rw [hAt] at hWrap; cases w'S <;> simp [WorkflowRecords.wrapStep] at hWrap
    · simp only [withBoard, FlowCore.jointReview.injEq, JointReviewProgress.JointState.delivery.injEq,
        WorkflowProgress.Board.wrap.injEq] at hEq
      have hAt := congrArg (fun xs => xs[bsS.length]?) hEq
      simp only [List.append_assoc, List.getElem?_append_right (Nat.le_refl _),
        Nat.sub_self, List.singleton_append, List.getElem?_cons_zero, Option.some.injEq] at hAt
      rw [hAt] at hWrap; cases w'S <;> simp [WorkflowRecords.wrapStep] at hWrap
  | .completeWrapMember (bs := bsS) hCoreS .. =>
    have hc1 : core = _ := congrArg UnifiedState.core hU1
    have hc2 : core = _ := congrArg UnifiedState.core hU2
    have hEq := hc1.symm.trans hc2
    rcases hCoreS with rfl | rfl
    · simp only [withBoard, FlowCore.singleBatch.injEq, WorkflowProgress.Board.wrap.injEq] at hEq
      have hAt := congrArg (fun xs => xs[bsS.length]?) hEq; simp at hAt
    · simp only [withBoard, FlowCore.jointReview.injEq, JointReviewProgress.JointState.delivery.injEq,
        WorkflowProgress.Board.wrap.injEq] at hEq
      have hAt := congrArg (fun xs => xs[bsS.length]?) hEq; simp at hAt
  | .completeReplacement0 hCoreS .. | .completeReplacement1 hCoreS .. =>
    have hc1 : core = _ := congrArg UnifiedState.core hU1
    have hc2 : core = _ := congrArg UnifiedState.core hU2
    have hEq := hc1.symm.trans hc2
    rcases hCoreS with rfl | rfl <;> cases hEq

/-- Missing/wrong withdrawal decision or non-cancelled result is refused. -/
theorem unauthorized_withdrawal_refused (col : WorkflowRecords.Intake) :
    WorkflowRecords.archiveWrite col .cancelled true .missing = none ∧
    (WorkflowRecords.archiveWrite col .cancelled true .different).any WorkflowRecords.readsCancelled = false ∧
    (WorkflowRecords.archiveWrite col .wontfix true .authorized).any WorkflowRecords.readsCancelled = false := by
  cases col <;> decide +kernel

/-- A `.deliver` slot can never be archived as cancelled across any reachable path. -/
theorem deliver_slot_cannot_archive {s t : UnifiedState}
    (p : WorkflowProgress.Path UnifiedStep s t)
    (hInit : ∀ sl ∈ s.slots, sl.goal = .deliver → sl.cancelArchived = none) :
    ∀ sl ∈ t.slots, sl.goal = .deliver → sl.cancelArchived = none := by
  induction p with
  | nil => exact hInit
  | cons e _ ih =>
    apply ih
    intro sl hsl hDeliv
    rcases e with ⟨_, h⟩
    match h with
    | .stepNonTerminalBoard _ | .stepJointPreDelivery _ _ | .advanceIntakeMember ..
    | .recordOrdinary .. | .recordWrapUpGrant .. | .proposeTriage .. | .decideTriageHuman ..
    | .decideTriageLeader .. | .acceptProposalsHuman .. | .acceptProposalsLeader ..
    | .pruneArchived | .deleteExternalTarget .. => exact hInit sl hsl hDeliv
    | .archiveCancelledMember (hGoal := hCan) .. =>
      simp only [replaceSlot, List.mem_append, List.mem_singleton] at hsl
      rcases hsl with (h | rfl) | h
      · exact hInit sl (by simp [h]) hDeliv
      · rw [hCan] at hDeliv; cases hDeliv
      · exact hInit sl (by simp [h]) hDeliv
    | .advanceWrapMember (sl := sl0) .. | .authorizeWrapUpGrant (sl := sl0) .. | .completeWrapMember (sl := sl0) .. =>
      simp only [replaceSlot, List.mem_append, List.mem_singleton] at hsl
      rcases hsl with (h | rfl) | h
      · exact hInit sl (by simp [h]) hDeliv
      · exact hInit sl0 (by simp) hDeliv
      · exact hInit sl (by simp [h]) hDeliv
    | .completeReplacement0 (s0 := a0) .. =>
      simp only [List.mem_cons, List.mem_nil_iff, or_false] at hsl
      rcases hsl with rfl | rfl | rfl
      · exact hInit a0 (by simp) hDeliv
      · exact hInit sl (by simp) hDeliv
      · exact hInit sl (by simp) hDeliv
    | .completeReplacement1 (s1 := a1) .. =>
      simp only [List.mem_cons, List.mem_nil_iff, or_false] at hsl
      rcases hsl with rfl | rfl | rfl
      · exact hInit sl (by simp) hDeliv
      · exact hInit a1 (by simp) hDeliv
      · exact hInit sl (by simp) hDeliv

private theorem foldObserve_append (target : String) (x : ResidualEffective.EffSt)
    (a b : List ResidualEffective.TriageEntry) :
    ResidualEffective.foldObserve target x (a ++ b) =
      ResidualEffective.foldObserve target (ResidualEffective.foldObserve target x a) b := by
  induction a generalizing x with
  | nil => rfl
  | cons hd tl ih => exact ih _

private theorem applyTriageList_agent_preserves_eff
    (author decision : String) (s : ProjectLedger)
    (entries : List (TriageInput × Option String)) (taskID itemID : String)
    (hEx : (s.cards taskID).isSome = true) :
    ((applyTriageList 1 author decision s entries).1.cards taskID).map (fun c => itemEffectiveState c itemID) =
      (s.cards taskID).map (fun c => itemEffectiveState c itemID) := by
  induction entries generalizing s with
  | nil => rfl
  | cons hd rest ih =>
    rcases hd with ⟨e, accFrom⟩
    unfold applyTriageList; dsimp only
    have hEx1 : ((updateMap s.cards e.taskID (some { cardOrInit s e.taskID with triage := (cardOrInit s e.taskID).triage ++ [⟨"rec-" ++ toString (s.seq + 1), e.itemID, e.state, e.ref, e.reason, author, 1, decision, accFrom, s.seq + 1⟩] })) taskID).isSome = true := by
      by_cases hEq : taskID = e.taskID
      · subst hEq; simp [updateMap]
      · simp [updateMap, hEq, hEx]
    rw [ih _ hEx1]
    by_cases hEq : taskID = e.taskID
    · subst hEq
      cases hc : s.cards e.taskID with
      | none => simp [hc] at hEx
      | some c =>
        simp only [updateMap, ↓reduceIte, Option.map_some, cardOrInit, hc,
          itemEffectiveState, itemEffSt, toEffEntries, List.map_append,
          List.map_cons, List.map_nil, foldObserve_append, ResidualEffective.foldObserve,
          toEffAuthorKind]
        have hPres := ResidualEffective.agent_never_changes_effective_state
          (ResidualEffective.foldObserve itemID ResidualEffective.initEffSt (toEffEntries c.triage))
          (e.itemID == itemID) e.state (hi32 (s.seq + 1)) (lo32 (s.seq + 1))
        dsimp only at hPres
        exact congrArg some hPres.2.2.2.2
    · simp [updateMap, hEq]

private theorem recordResidualsStep_preserves_triage {s s' : ProjectLedger}
    {taskID groupID : String} {grant noneFlag : Bool} {cats : List Nat} {cur : List LedgerItem}
    (hRec : recordResidualsStep s taskID groupID grant noneFlag cats = some (s', cur)) (tid : String) :
    (s'.cards tid).map CardLedger.triage =
      if tid = taskID then some (cardOrInit s taskID).triage else (s.cards tid).map CardLedger.triage := by
  unfold recordResidualsStep at hRec
  cases hCol : s.boardCards taskID with
  | none => rw [hCol] at hRec; cases hRec
  | some col =>
    rw [hCol] at hRec; dsimp only at hRec
    repeat (split at hRec; · cases hRec)
    injection hRec with hEq
    have hs' := congrArg Prod.fst hEq; subst hs'
    by_cases ht : tid = taskID
    · subst ht; simp [updateMap]
    · simp [updateMap, ht]

private theorem appendReviewDisps_preserves_triage (taskID groupID : String) (seq seq' : Nat)
    (c c' : CardLedger) (disps : List ReviewDispInput)
    (hApp : appendReviewDisps taskID groupID seq c disps = some (seq', c')) :
    c'.triage = c.triage := by
  induction disps generalizing seq c with
  | nil =>
    simp only [appendReviewDisps, Option.some.injEq, Prod.mk.injEq] at hApp
    exact hApp.2 ▸ rfl
  | cons d rest ih =>
    unfold appendReviewDisps at hApp
    cases hcat : reviewCategoryOf d with
    | none => rw [hcat] at hApp; exact ih seq c hApp
    | some cat =>
      rw [hcat] at hApp
      by_cases hDup : hasReviewSnapshot c.items d.runID d.findingID = true
      · simp only [hDup, ↓reduceIte] at hApp; exact ih seq c hApp
      · simp only [hDup, Bool.false_eq_true, ↓reduceIte] at hApp
        by_cases hRoom : (ResidualLedger.counterWritable64 seq && ResidualLedger.counterWritable64 c.next) = true
        · simp only [hRoom, ↓reduceIte] at hApp
          let cNext : CardLedger := { c with
            next := c.next + 1
            items := c.items ++ [⟨makeItemID taskID c.next, taskID, groupID,
              .review d.runID d.findingID d.recordID d.status, cat,
              d.original, d.basis, d.evidencePath, d.author, false, seq + 1⟩] }
          exact ih (seq + 1) cNext hApp
        · simp only [hRoom, Bool.false_eq_true, ↓reduceIte] at hApp; cases hApp

private theorem if_not_none_eq_some {α : Type} {b : Bool} {body : Option α} {x : α}
    (h : (if (!b) = true then none else body) = some x) : body = some x := by
  cases b <;> simp at h
  exact h

private theorem stageDone_preserves_decision {s s' : ProjectLedger}
    {taskID groupID : String} {sv av ba : Bool} {disps : List ReviewDispInput}
    (hStage : stageDoneResidualsStep s taskID groupID sv av ba disps = some s')
    (tid itemID : String) (hEx : (s.cards tid).isSome = true) :
    (s'.cards tid).map (fun c => itemEffectiveState c itemID) =
      (s.cards tid).map (fun c => itemEffectiveState c itemID) := by
  unfold stageDoneResidualsStep at hStage; dsimp only at hStage
  have hRun := if_not_none_eq_some hStage
  cases hApp : appendReviewDisps taskID groupID s.seq (cardOrInit s taskID) (selectLatestCardDisps taskID disps) with
  | none => rw [hApp] at hRun; cases hRun
  | some pair =>
    rcases pair with ⟨seq', c'⟩
    rw [hApp] at hRun; dsimp only at hRun
    by_cases hSame : (c' == cardOrInit s taskID) = true
    · simp only [hSame, ↓reduceIte, Option.some.injEq] at hRun
      subst hRun; rfl
    · simp only [hSame, Bool.false_eq_true, ↓reduceIte, Option.some.injEq] at hRun
      subst hRun
      have hTr := appendReviewDisps_preserves_triage taskID groupID s.seq seq'
        (cardOrInit s taskID) c' (selectLatestCardDisps taskID disps) hApp
      by_cases ht : tid = taskID
      · subst ht
        cases hc : s.cards tid with
        | none => simp [hc] at hEx
        | some c0 =>
          simp only [updateMap, ↓reduceIte, Option.map_some, itemEffectiveState, itemEffSt]
          rw [hTr]; simp [cardOrInit, hc]
      · simp [updateMap, ht]

private theorem recordResiduals_preserves_decision {s s' : ProjectLedger}
    {taskID groupID : String} {grant noneFlag : Bool} {cats : List Nat} {cur : List LedgerItem}
    (hRec : recordResidualsStep s taskID groupID grant noneFlag cats = some (s', cur))
    (tid itemID : String) (hEx : (s.cards tid).isSome = true) :
    (s'.cards tid).map (fun c => itemEffectiveState c itemID) =
      (s.cards tid).map (fun c => itemEffectiveState c itemID) := by
  have hT := recordResidualsStep_preserves_triage hRec tid
  cases hc : s.cards tid with
  | none => simp [hc] at hEx
  | some c0 =>
    by_cases ht : tid = taskID
    · subst ht
      simp only [↓reduceIte, cardOrInit, hc] at hT
      cases hc' : s'.cards tid with
      | none => simp [hc'] at hT
      | some c1 =>
        simp only [hc', Option.map_some, Option.some.injEq] at hT
        simp only [Option.map_some, itemEffectiveState, itemEffSt, hT]
    · simp only [ht, ↓reduceIte, hc, Option.map_some] at hT
      cases hc' : s'.cards tid with
      | none => simp [hc'] at hT
      | some c1 =>
        simp only [hc', Option.map_some, Option.some.injEq] at hT
        simp only [Option.map_some, itemEffectiveState, itemEffSt, hT]

/-- No non-human/non-leader step can EVER change `decisionView` of any recorded
card item. -/
theorem agent_only_step_preserves_decision_view {k : StepKind} {s t : UnifiedState}
    (e : LabeledStep k s t) (hNo : k.isHumanOrLeaderTriage = false)
    (tid itemID : String) (hEx : (s.ledger.cards tid).isSome = true) :
    decisionView t tid itemID = decisionView s tid itemID := by
  cases e with
  | stepNonTerminalBoard | stepJointPreDelivery | advanceIntakeMember
  | archiveCancelledMember | advanceWrapMember | authorizeWrapUpGrant
  | deleteExternalTarget => rfl
  | pruneArchived => simp [decisionView, prune_preserves_residual_ledger]
  | recordOrdinary _ _ _ _ _ _ _ hRec => exact recordResiduals_preserves_decision hRec tid itemID hEx
  | recordWrapUpGrant _ _ _ _ _ _ _ hRec => exact recordResiduals_preserves_decision hRec tid itemID hEx
  | completeWrapMember _ _ _ _ _ _ hStage => exact stageDone_preserves_decision hStage tid itemID hEx
  | completeReplacement0 _ _ _ _ _ hStage => exact stageDone_preserves_decision hStage tid itemID hEx
  | completeReplacement1 _ _ _ _ _ hStage => exact stageDone_preserves_decision hStage tid itemID hEx
  | proposeTriage author entries hTr =>
    unfold triageBatchStep at hTr; dsimp only at hTr
    repeat (split at hTr; · cases hTr)
    injection hTr with hEq
    have hs' := congrArg Prod.fst hEq; subst hs'
    exact applyTriageList_agent_preserves_eff author "" _ _ tid itemID hEx
  | decideTriageHuman | decideTriageLeader | acceptProposalsHuman | acceptProposalsLeader =>
    cases hNo

/-- Refusal preservation across pre-delivery `JointStep → UnifiedStep`. -/
theorem not_joint_pre_delivery_step_refused
    {j₁ j₂ : JointReviewProgress.JointState} {slots : List MemberSlot} {l : ProjectLedger}
    (hPre : ∀ b, j₁ ≠ .delivery b) (hNe : j₁ ≠ j₂)
    (hNo : ¬ JointReviewProgress.JointStep j₁ j₂) :
    ¬ UnifiedStep ⟨.jointReview j₁, slots, l⟩ ⟨.jointReview j₂, slots, l⟩ := by
  rintro ⟨k, hStep⟩
  generalize hU1 : (⟨.jointReview j₁, slots, l⟩ : UnifiedState) = u1 at hStep
  generalize hU2 : (⟨.jointReview j₂, slots, l⟩ : UnifiedState) = u2 at hStep
  cases hStep with
  | stepNonTerminalBoard hLift =>
    cases hLift with
    | single _ => cases (congrArg UnifiedState.core hU1)
    | joint _ =>
      have hc1 := congrArg UnifiedState.core hU1
      injection hc1 with hj; exact hPre _ hj
  | stepJointPreDelivery _ hj =>
    have hc1 := congrArg UnifiedState.core hU1
    have hc2 := congrArg UnifiedState.core hU2
    injection hc1 with h1; injection hc2 with h2
    subst h1; subst h2; exact hNo hj
  | advanceIntakeMember | archiveCancelledMember => cases (congrArg UnifiedState.core hU1)
  | advanceWrapMember hCoreS | completeWrapMember hCoreS
  | completeReplacement0 hCoreS | completeReplacement1 hCoreS =>
    have hc1 := congrArg UnifiedState.core hU1
    rcases hCoreS with rfl | rfl
    · cases hc1
    · injection hc1 with hj; exact hPre _ hj
  | authorizeWrapUpGrant | recordOrdinary | recordWrapUpGrant | proposeTriage
  | decideTriageHuman | decideTriageLeader | acceptProposalsHuman
  | acceptProposalsLeader | pruneArchived | deleteExternalTarget =>
    have hEq := (congrArg UnifiedState.core hU1).trans (congrArg UnifiedState.core hU2).symm
    injection hEq with hj; exact hNe hj

/-- Operational authorization matrix directly tying `requiresHumanOrLeaderAuth`
to actual `LabeledStep` / `UnifiedStep` transitions. -/
theorem authorization_matrix_refines_steps :
    (∀ {k : StepKind} {s t : UnifiedState} (_e : LabeledStep k s t) (tid itemID : String),
      (s.ledger.cards tid).isSome = true →
      decisionView t tid itemID ≠ decisionView s tid itemID →
      k.isHumanOrLeaderTriage = true) ∧
    (∀ (col : WorkflowRecords.Intake),
      WorkflowRecords.archiveWrite col .cancelled true .missing = none ∧
      (WorkflowRecords.archiveWrite col .cancelled true .different).any WorkflowRecords.readsCancelled = false) ∧
    (requiresHumanOrLeaderAuth .completeCardNoResiduals = false ∧
     requiresHumanOrLeaderAuth .completeCardWithOpenResiduals = false ∧
     requiresHumanOrLeaderAuth .completeCardUnderWrapUpGrant = false ∧
     requiresHumanOrLeaderAuth .writeAgentProposal = false ∧
     requiresHumanOrLeaderAuth (.settleResidualDecision 2) = true ∧
     requiresHumanOrLeaderAuth .acceptPendingProposals = true ∧
     requiresHumanOrLeaderAuth .withdrawCancelCard = true) := by
  refine ⟨?_, ?_, by decide⟩
  · intro k s t e tid itemID hEx hDiff
    cases h : k.isHumanOrLeaderTriage with
    | true => rfl
    | false => exact absurd (agent_only_step_preserves_decision_view e h tid itemID hEx) hDiff
  · intro col
    exact ⟨(unauthorized_withdrawal_refused col).1, (unauthorized_withdrawal_refused col).2.1⟩

def audited : List Lean.Name := [
  ``unified_step_preserves_goals,
  ``unified_path_preserves_goals,
  ``missing_record_blocks_wrap_done_step,
  ``wrapup_grant_requires_wrap_window,
  ``unauthorized_withdrawal_refused,
  ``deliver_slot_cannot_archive,
  ``agent_only_step_preserves_decision_view,
  ``not_joint_pre_delivery_step_refused,
  ``authorization_matrix_refines_steps
]

end KanderFormal.Proofs.ResidualProgress
