import KanderFormal.Proofs.ServerClaim
import KanderFormal.Proofs.ServerRequest
import KanderFormal.Proofs.WorkerDelivery
import KanderFormal.Proofs.WorkerAnswerReplay
import KanderFormal.Proofs.WorkerGuards

/-!
Joint transition model and safety invariant for `ServerClaim` × `ServerRequest`
× `WorkerDelivery` × per-kind `WorkerAnswerReplay` slots (`typed`, `result`,
`rejection`) × `WorkerGuards` (`internal/server/requests.go`,
`internal/worker/{deliver,ack,answer_replay}.go`).

Key production properties faithfully modeled:
- `replayTable` maintains independent per-kind slots (`typedSlot`, `resultSlot`,
  `rejSlot`), each paired with its carried `ExpectedRevision` (`typedExpRev`,
  `resultExpRev`, `rejExpRev`), and server idempotency receipts
  (`typedReceiptRev`, `resultReceiptRev`, `rejReceiptRev`).
- `workerRebuildAckedRevGe3` models `rebuildAnswers` (`answer_replay.go:345-406`):
  when `noteKind = .acked ∧ req.rev ≥ 3`, it simultaneously populates BOTH
  `typedSlot` (`expRev = req.rev - 2`) AND `resultSlot` (`expRev = req.rev - 1`).
- Rebuilt attempt sends route through either (a) server idempotency receipt hit
  matching `receiptRev` (`workerSendRebuiltReceiptHit`) or (b) direct
  `ServerRequest` revision-fence refusal (`workerSendRebuiltServerRefused`),
  using `ServerRequest.answer_expected` to prove both `ServerRequest.answer` and
  `ServerRequest.answerSame` return `none` whenever `0 < expRev < s.req.rev`.
-/
namespace KanderFormal.Proofs.WorkerRequestProgress

open KanderFormal KanderFormal.Proofs.Scalar

abbrev SC := KanderFormal.Machines.ServerClaim.serverClaimMachine
abbrev SR := KanderFormal.Machines.ServerRequest.serverRequestMachine
abbrev WD := KanderFormal.Machines.WorkerDelivery.workerDeliveryMachine
abbrev WAR := KanderFormal.Machines.WorkerAnswerReplay.workerAnswerReplayMachine
abbrev WG := KanderFormal.Machines.WorkerGuards.workerGuardsMachine

/-- Finite path of a transition relation. -/
inductive Path {α : Type} (R : α → α → Prop) : α → α → Prop where
  | nil (a : α) : Path R a a
  | cons {a b c : α} : R a b → Path R b c → Path R a c

theorem Path.trans {α : Type} {R : α → α → Prop} {a b c : α}
    (p1 : Path R a b) (p2 : Path R b c) : Path R a c := by
  induction p1 with
  | nil _ => exact p2
  | cons h _ ih => exact .cons h (ih p2)

/-- Explicit external TCB assumptions required for request convergence liveness. -/
structure ExternalTCB (rqP : Params) (rev : Nat) where
  leanKernelAndStdAxioms : Prop
  atomicCredentialAndBoardTransactions : Prop
  holderDecisionOrHandoffAvailable : Prop
  revHeadroom : rev + 1 ≤ rqP "maxRev"

/-- Exact server-side note class carried on the collaboration request. -/
inductive ReqNoteKind where
  | none
  | reserved
  | legacyReserved
  | typed
  | acked
  | rejected
  | holderNote
  deriving DecidableEq, Repr

/-- Per-kind key in `replayTable` (`answer_replay.go:70-79`). -/
inductive SlotKind where
  | typed
  | result
  | rejection
  deriving DecidableEq, Repr

def SlotKind.toNat : SlotKind → Nat
  | .typed => 0
  | .result => 1
  | .rejection => 2

/-- Joint state coupling `ServerClaim`, `ServerRequest`, `WorkerDelivery`,
three per-kind `WorkerAnswerReplay` slots (`typedSlot`, `resultSlot`, `rejSlot`)
with their carried `ExpectedRevision` values, server idempotency receipts,
`tableRebuilt`, and `noteKind`. -/
structure JointState where
  claim : ServerClaim.Cl
  req : ServerRequest.Rq
  deliv : WorkerDelivery.Wd
  typedSlot : WorkerAnswerReplay.War
  typedExpRev : Nat
  resultSlot : WorkerAnswerReplay.War
  resultExpRev : Nat
  rejSlot : WorkerAnswerReplay.War
  rejExpRev : Nat
  typedReceiptRev : Nat
  resultReceiptRev : Nat
  rejReceiptRev : Nat
  tableRebuilt : Bool
  noteKind : ReqNoteKind

def initWar : WorkerAnswerReplay.War := ⟨0, 0, false, false, false, false, 0⟩

def initJoint : JointState where
  claim := ⟨false, 0, 0, false⟩
  req := ⟨0, 0, 0, false, 0⟩
  deliv := ⟨0, false, 0, 0⟩
  typedSlot := initWar
  typedExpRev := 0
  resultSlot := initWar
  resultExpRev := 0
  rejSlot := initWar
  rejExpRev := 0
  typedReceiptRev := 0
  resultReceiptRev := 0
  rejReceiptRev := 0
  tableRebuilt := false
  noteKind := .none

def wgZero : WorkerGuards.Wg := ⟨0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0⟩

def JointState.slot (s : JointState) : SlotKind → WorkerAnswerReplay.War
  | .typed => s.typedSlot
  | .result => s.resultSlot
  | .rejection => s.rejSlot

def JointState.expRev (s : JointState) : SlotKind → Nat
  | .typed => s.typedExpRev
  | .result => s.resultExpRev
  | .rejection => s.rejExpRev

def JointState.receiptRev (s : JointState) : SlotKind → Nat
  | .typed => s.typedReceiptRev
  | .result => s.resultReceiptRev
  | .rejection => s.rejReceiptRev

def JointState.setSlot (s : JointState) (k : SlotKind) (w : WorkerAnswerReplay.War) (er : Nat) : JointState :=
  match k with
  | .typed => { s with typedSlot := w, typedExpRev := er }
  | .result => { s with resultSlot := w, resultExpRev := er }
  | .rejection => { s with rejSlot := w, rejExpRev := er }

/-- Direct `ServerRequest` revision fence theorem: whenever an answer carries a
non-zero `ExpectedRevision` strictly below the request's current `rev`, BOTH
`ServerRequest.answer` AND `ServerRequest.answerSame` refuse (return `none`). -/
theorem serverRequest_refuses_older_expected_rev (rqP : Params) (rq : ServerRequest.Rq)
    (holder : Bool) (cgen ans expRev card : Nat) (sameNote window : Bool)
    (hPos : 0 < expRev) (hLt : expRev < rq.rev) :
    step SR rqP (ServerRequest.enc rq)
      ⟨"answer", [boolV holder, natV cgen, enumV ans, natV expRev, boolV sameNote, boolV window, natV card]⟩ = none ∧
    step SR rqP (ServerRequest.enc rq)
      ⟨"answerSame", [boolV holder, natV cgen, enumV ans, natV expRev, boolV sameNote, boolV window, natV card]⟩ = none := by
  have ⟨hA, hS⟩ := ServerRequest.answer_expected rqP rq holder cgen ans expRev sameNote window card
  constructor
  · by_cases h : step SR rqP (ServerRequest.enc rq)
        ⟨"answer", [boolV holder, natV cgen, enumV ans, natV expRev, boolV sameNote, boolV window, natV card]⟩ = none
    · exact h
    · rcases hA h with h0 | hEq <;> omega
  · by_cases h : step SR rqP (ServerRequest.enc rq)
        ⟨"answerSame", [boolV holder, natV cgen, enumV ans, natV expRev, boolV sameNote, boolV window, natV card]⟩ = none
    · exact h
    · rcases hS h with h0 | hEq <;> omega

/-- Helper: step a slot to `holderFinal` if not already there. -/
def holderDoneRel (wrP : Params) (w w' : WorkerAnswerReplay.War) : Prop :=
  if w.srv ≠ 3 then step WAR wrP (WorkerAnswerReplay.enc w) ⟨"holderDone", []⟩ = some (WorkerAnswerReplay.enc w')
  else w' = w

/-- Atomic cross-component transition relation stepping `ServerClaim`,
`ServerRequest`, `WorkerDelivery`, per-kind `WorkerAnswerReplay` slots, and
`WorkerGuards` directly via `KanderFormal.step`. -/
inductive JointStep (clP rqP wdP wrP : Params) : JointState → JointState → Prop where
  | claimTask {s : JointState} {cl' : ServerClaim.Cl}
      (hNoReq : s.req.st = 0)
      (hCl : step SC clP (ServerClaim.enc s.claim) ⟨"claim", [boolV true]⟩ = some (ServerClaim.enc cl')) :
      JointStep clP rqP wdP wrP s { s with claim := cl' }
  | createRequest {s : JointState} {rq' : ServerRequest.Rq} (prop : Bool) (inRev : Nat)
      (hStand : step SC clP (ServerClaim.enc s.claim) ⟨"standing", [natV s.claim.gen]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"create", [boolV s.claim.held, boolV true, natV s.claim.gen, boolV prop, natV inRev]⟩ =
        some (ServerRequest.enc rq')) :
      JointStep clP rqP wdP wrP s { s with req := rq', noteKind := .none }
  | seedLegacyReservation {s : JointState} {rq' : ServerRequest.Rq} {wd' : WorkerDelivery.Wd} {wg1 : WorkerGuards.Wg}
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV s.req.rev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"seedLegacy", []⟩ = some (WorkerDelivery.enc wd'))
      (hSkip : step WG wrP (WorkerGuards.enc wgZero) ⟨"candidateFilter", [enumV 1, boolV false, boolV true, boolV false]⟩ = some (WorkerGuards.enc wg1))
      (hSkipV : wg1.candidate = 0) :
      JointStep clP rqP wdP wrP s { s with req := rq', deliv := wd', noteKind := .legacyReserved }
  | workerReserve {s : JointState} {rq' : ServerRequest.Rq} {wd' : WorkerDelivery.Wd} {wg1 : WorkerGuards.Wg}
      (hCand : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"candidateFilter", [enumV 0, boolV false, boolV true, boolV s.deliv.delivered]⟩ = some (WorkerGuards.enc wg1))
      (hCandV : wg1.candidate = 1)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV s.req.rev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"reserve", []⟩ = some (WorkerDelivery.enc wd')) :
      JointStep clP rqP wdP wrP s { s with req := rq', deliv := wd', noteKind := .reserved }
  | workerResume {s : JointState} {wd' : WorkerDelivery.Wd} {wg1 : WorkerGuards.Wg}
      (hNote : s.noteKind = .reserved)
      (hCand : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"candidateFilter", [enumV 1, boolV true, boolV true, boolV s.deliv.delivered]⟩ = some (WorkerGuards.enc wg1))
      (hCandV : wg1.candidate = 2)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answerSame", [boolV true, natV s.claim.gen, enumV 2, natV s.req.rev, boolV true, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc s.req))
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"resume", []⟩ = some (WorkerDelivery.enc wd')) :
      JointStep clP rqP wdP wrP s { s with deliv := wd' }
  | workerAbortBeforeMark {s : JointState} {wd' : WorkerDelivery.Wd}
      (hExists : s.req.st ≠ 0)
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"abortBeforeMark", []⟩ = some (WorkerDelivery.enc wd')) :
      JointStep clP rqP wdP wrP s { s with deliv := wd' }
  | workerMarkDelivered {s : JointState} {wd' : WorkerDelivery.Wd}
      (hExists : s.req.st ≠ 0)
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"markDelivered", []⟩ = some (WorkerDelivery.enc wd')) :
      JointStep clP rqP wdP wrP s { s with deliv := wd' }
  | workerTypePrompt {s : JointState} {wd' : WorkerDelivery.Wd} (ok : Bool)
      (hExists : s.req.st ≠ 0)
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"typePrompt", [boolV ok]⟩ = some (WorkerDelivery.enc wd')) :
      JointStep clP rqP wdP wrP s { s with deliv := wd' }
  | workerSubmitTyped {s : JointState} {wr' : WorkerAnswerReplay.War}
      (hExists : s.req.st ≠ 0)
      (hPr : s.deliv.stage = 3)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.typedSlot) ⟨"submit", [enumV 0]⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with typedSlot := wr', typedExpRev := s.req.rev }
  | workerSendTypedOk {s : JointState} {rq' : ServerRequest.Rq} {wd' : WorkerDelivery.Wd}
      {wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hFresh : s.typedSlot.rebuilt = false ∧ s.typedSlot.openKind = 0)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"answerSendClassify", [boolV true, enumV 0, boolV true, enumV 0, boolV false]⟩ = some (WorkerGuards.enc wg1))
      (hClsV : wg1.send = 0)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV s.typedExpRev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"recordTyped", []⟩ = some (WorkerDelivery.enc wd'))
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.typedSlot) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with
        req := rq', deliv := wd', typedSlot := wr', typedExpRev := 0,
        typedReceiptRev := s.typedExpRev, noteKind := .typed }
  | workerSubmitAck {s : JointState} {wr' : WorkerAnswerReplay.War}
      (hExists : s.req.st ≠ 0)
      (hPr : s.deliv.stage = 3)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot) ⟨"submit", [enumV 1]⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with resultSlot := wr', resultExpRev := s.req.rev }
  | workerSendAckOk {s : JointState} {rq' : ServerRequest.Rq} {wd' : WorkerDelivery.Wd}
      {wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hFresh : s.resultSlot.rebuilt = false ∧ s.resultSlot.openKind = 1)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"answerSendClassify", [boolV true, enumV 0, boolV true, enumV 1, boolV false]⟩ = some (WorkerGuards.enc wg1))
      (hClsV : wg1.send = 0)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV s.resultExpRev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"recordAck", []⟩ = some (WorkerDelivery.enc wd'))
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with
        req := rq', deliv := wd', resultSlot := wr', resultExpRev := 0,
        resultReceiptRev := s.resultExpRev, noteKind := .acked }
  | workerAckRevConflictFallback {s : JointState} {wr' : WorkerAnswerReplay.War} {wg1 wg2 : WorkerGuards.Wg}
      (hExists : s.req.st ≠ 0)
      (hRef : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"answerRefusalClassify", [boolV true, boolV false, enumV 0]⟩ = some (WorkerGuards.enc wg1))
      (hRefV : wg1.refusal = 1)
      (hCls : step WG wrP (WorkerGuards.enc wg1)
        ⟨"answerSendClassify", [boolV false, enumV 1, boolV true, enumV 1, boolV false]⟩ = some (WorkerGuards.enc wg2))
      (hClsV : wg2.send = 1)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot) ⟨"sendRevConflict", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with resultSlot := wr' }
  | workerFallbackResolve {s : JointState} {wr' : WorkerAnswerReplay.War}
      (hExists : s.req.st ≠ 0)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot) ⟨"fallbackResolve", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with
        resultSlot := wr', resultExpRev := if wr'.attempt = 1 then s.req.rev else 0 }
  | workerSubmitRejection {s : JointState} {wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hProp : s.req.prop = true ∧ (s.req.st = 1 ∨ s.req.st = 2))
      (hUsab : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"proposalUsability", [boolV true, boolV false, boolV true, boolV true]⟩ = some (WorkerGuards.enc wg1))
      (hUsabV : wg1.proposal = 2)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.rejSlot) ⟨"submit", [enumV 2]⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with rejSlot := wr', rejExpRev := s.req.rev }
  | workerSendRejectionOk {s : JointState} {rq' : ServerRequest.Rq} {wd' : WorkerDelivery.Wd}
      {wr' : WorkerAnswerReplay.War}
      (hFresh : s.rejSlot.rebuilt = false ∧ s.rejSlot.openKind = 2)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 4, natV s.rejExpRev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"rejectProposal", []⟩ = some (WorkerDelivery.enc wd') ∨
        step WD wdP (WorkerDelivery.enc s.deliv) ⟨"recheckReject", []⟩ = some (WorkerDelivery.enc wd'))
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.rejSlot) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with
        req := rq', deliv := wd', rejSlot := wr', rejExpRev := 0,
        rejReceiptRev := s.rejExpRev, noteKind := .rejected }
  | workerSettleDrop {s : JointState} (k : SlotKind) {wr' : WorkerAnswerReplay.War}
      (hExists : s.req.st ≠ 0)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc (s.slot k)) ⟨"settleDrop", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s (s.setSlot k wr' 0)
  | workerRestart {s : JointState} {wd' : WorkerDelivery.Wd} {wt' wr' wj' : WorkerAnswerReplay.War}
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"workerRestart", []⟩ = some (WorkerDelivery.enc wd'))
      (hWt : step WAR wrP (WorkerAnswerReplay.enc s.typedSlot) ⟨"workerRestart", []⟩ = some (WorkerAnswerReplay.enc wt'))
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot) ⟨"workerRestart", []⟩ = some (WorkerAnswerReplay.enc wr'))
      (hWj : step WAR wrP (WorkerAnswerReplay.enc s.rejSlot) ⟨"workerRestart", []⟩ = some (WorkerAnswerReplay.enc wj')) :
      JointStep clP rqP wdP wrP s { s with
        deliv := wd',
        typedSlot := wt', typedExpRev := 0,
        resultSlot := wr', resultExpRev := 0,
        rejSlot := wj', rejExpRev := 0,
        tableRebuilt := false }
  | workerRebuildTypedOnly {s : JointState} {wt' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hNotReb : s.tableRebuilt = false)
      (hNote : s.noteKind = .typed ∧ s.req.st = 2 ∧ 2 ≤ s.req.rev)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"rebuildClassify", [boolV true, boolV true, enumV (if s.req.rev = 2 then 1 else 2), enumV 0, enumV 0]⟩ =
        some (WorkerGuards.enc wg1))
      (hAct : wg1.rebuild = 1)
      (hWt : step WAR wrP (WorkerAnswerReplay.enc s.typedSlot) ⟨"rebuild", []⟩ = some (WorkerAnswerReplay.enc wt')) :
      JointStep clP rqP wdP wrP s { s with
        typedSlot := wt', typedExpRev := if wt'.attempt = 1 then s.req.rev - 1 else 0,
        tableRebuilt := true }
  | workerRebuildAckedRev2 {s : JointState} {wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hNotReb : s.tableRebuilt = false)
      (hNote : s.noteKind = .acked ∧ s.req.st = 2 ∧ s.req.rev = 2)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"rebuildClassify", [boolV true, boolV true, enumV 1, enumV 0, enumV 1]⟩ =
        some (WorkerGuards.enc wg1))
      (hAct : wg1.rebuild = 2)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot) ⟨"rebuild", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with
        resultSlot := wr', resultExpRev := if wr'.attempt = 1 then 1 else 0,
        tableRebuilt := true }
  | workerRebuildAckedRevGe3 {s : JointState} {wt' wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hNotReb : s.tableRebuilt = false)
      (hNote : s.noteKind = .acked ∧ s.req.st = 2 ∧ 3 ≤ s.req.rev)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"rebuildClassify", [boolV true, boolV true, enumV 2, enumV 0, enumV 1]⟩ =
        some (WorkerGuards.enc wg1))
      (hAct : wg1.rebuild = 3)
      (hWt : step WAR wrP (WorkerAnswerReplay.enc s.typedSlot) ⟨"rebuild", []⟩ = some (WorkerAnswerReplay.enc wt'))
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot) ⟨"rebuild", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with
        typedSlot := wt', typedExpRev := if wt'.attempt = 1 then s.req.rev - 2 else 0,
        resultSlot := wr', resultExpRev := if wr'.attempt = 1 then s.req.rev - 1 else 0,
        tableRebuilt := true }
  | workerRebuildRejected {s : JointState} {wj' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hNotReb : s.tableRebuilt = false)
      (hNote : s.noteKind = .rejected ∧ s.req.st = 4 ∧ 2 ≤ s.req.rev)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"rebuildClassify", [boolV true, boolV true, enumV (if s.req.rev = 2 then 1 else 2), enumV 1, enumV 2]⟩ =
        some (WorkerGuards.enc wg1))
      (hAct : wg1.rebuild = 4)
      (hWj : step WAR wrP (WorkerAnswerReplay.enc s.rejSlot) ⟨"rebuild", []⟩ = some (WorkerAnswerReplay.enc wj')) :
      JointStep clP rqP wdP wrP s { s with
        rejSlot := wj', rejExpRev := if wj'.attempt = 1 then s.req.rev - 1 else 0,
        tableRebuilt := true }
  | workerRebuildNone {s : JointState}
      (hNotReb : s.tableRebuilt = false) :
      JointStep clP rqP wdP wrP s { s with tableRebuilt := true }
  | workerSendRebuiltReceiptHit {s : JointState} (k : SlotKind) {wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hExists : s.req.st ≠ 0)
      (hReb : (s.slot k).rebuilt = true ∧ (s.slot k).attempt = 1)
      (hRcpt : s.receiptRev k ≠ 0 ∧ s.expRev k = s.receiptRev k)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"answerSendClassify", [boolV true, enumV 0, boolV true, enumV k.toNat, boolV true]⟩ = some (WorkerGuards.enc wg1))
      (hOk : wg1.send = 0)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc (s.slot k)) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s (s.setSlot k wr' 0)
  | workerSendRebuiltServerRefused {s : JointState} (k : SlotKind) (ans : Nat)
      {wr' : WorkerAnswerReplay.War} {wg1 wg2 : WorkerGuards.Wg}
      (hExists : s.req.st ≠ 0)
      (hReb : (s.slot k).rebuilt = true ∧ (s.slot k).attempt = 1)
      (hSrAnsNone : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV ans, natV (s.expRev k), boolV false, boolV true, natV s.req.prev]⟩ = none)
      (hSrSameNone : step SR rqP (ServerRequest.enc s.req)
        ⟨"answerSame", [boolV true, natV s.claim.gen, enumV ans, natV (s.expRev k), boolV true, boolV true, natV s.req.prev]⟩ = none)
      (hRef : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"answerRefusalClassify", [boolV true, boolV false, enumV 0]⟩ = some (WorkerGuards.enc wg1))
      (hRefV : wg1.refusal = 1)
      (hCls : step WG wrP (WorkerGuards.enc wg1)
        ⟨"answerSendClassify", [boolV false, enumV 1, boolV true, enumV k.toNat, boolV true]⟩ = some (WorkerGuards.enc wg2))
      (hDropV : wg2.send = 3)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc (s.slot k)) ⟨"settleDrop", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s (s.setSlot k wr' 0)
  | holderAnswerTerminal {s : JointState} {rq' : ServerRequest.Rq} {wd' : WorkerDelivery.Wd}
      {wt' wr' wj' : WorkerAnswerReplay.War} (ans : Nat)
      (hAns : ans = 3 ∨ ans = 4)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV ans, natV 0, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWd : if s.deliv.srv ≠ 5 ∧ s.deliv.srv ≠ 6 then
          step WD wdP (WorkerDelivery.enc s.deliv) ⟨"holderFinish", []⟩ = some (WorkerDelivery.enc wd')
        else wd' = s.deliv)
      (hWt : holderDoneRel wrP s.typedSlot wt')
      (hWr : holderDoneRel wrP s.resultSlot wr')
      (hWj : holderDoneRel wrP s.rejSlot wj') :
      JointStep clP rqP wdP wrP s { s with
        req := rq', deliv := wd', typedSlot := wt', resultSlot := wr', rejSlot := wj', noteKind := .holderNote }
  | leaseExpire {s : JointState} {cl' : ServerClaim.Cl}
      (hCl : step SC clP (ServerClaim.enc s.claim) ⟨"expire", []⟩ = some (ServerClaim.enc cl')) :
      JointStep clP rqP wdP wrP s { s with claim := cl' }
  | handoffSupersede {s : JointState} {cl' : ServerClaim.Cl} {rq' : ServerRequest.Rq}
      {wd' : WorkerDelivery.Wd} {wt' wr' wj' : WorkerAnswerReplay.War}
      (hCl : step SC clP (ServerClaim.enc s.claim)
        ⟨"takeover", [natV s.claim.gen, boolV true, boolV false, natV 0, natV 0]⟩ = some (ServerClaim.enc cl'))
      (hRq : step SR rqP (ServerRequest.enc s.req) ⟨"supersede", [natV cl'.gen]⟩ = some (ServerRequest.enc rq'))
      (hWd : if s.deliv.srv ≠ 5 ∧ s.deliv.srv ≠ 6 then
          step WD wdP (WorkerDelivery.enc s.deliv) ⟨"holderFinish", []⟩ = some (WorkerDelivery.enc wd')
        else wd' = s.deliv)
      (hWt : holderDoneRel wrP s.typedSlot wt')
      (hWr : holderDoneRel wrP s.resultSlot wr')
      (hWj : holderDoneRel wrP s.rejSlot wj') :
      JointStep clP rqP wdP wrP s { s with
        claim := cl', req := rq', deliv := wd', typedSlot := wt', resultSlot := wr', rejSlot := wj', noteKind := .holderNote }

/-- Cross-kernel joint safety invariant across all 3 replay slots, proving
every open rebuilt attempt carries a non-zero `ExpectedRevision` strictly below
the current server request revision (`0 < expRev < s.req.rev`). -/
structure JointInv (clP rqP wdP wrP : Params) (s : JointState) : Prop where
  claimReach : Reachable SC clP (ServerClaim.enc s.claim)
  reqReach : Reachable SR rqP (ServerRequest.enc s.req)
  delivReach : Reachable WD wdP (WorkerDelivery.enc s.deliv)
  typedReach : Reachable WAR wrP (WorkerAnswerReplay.enc s.typedSlot)
  resultReach : Reachable WAR wrP (WorkerAnswerReplay.enc s.resultSlot)
  rejReach : Reachable WAR wrP (WorkerAnswerReplay.enc s.rejSlot)
  absentClean : s.req.st = 0 →
    s.deliv.srv = 0 ∧ s.typedSlot.srv = 0 ∧ s.resultSlot.srv = 0 ∧ s.rejSlot.srv = 0 ∧
    s.noteKind = .none ∧ s.typedSlot.attempt = 0 ∧ s.resultSlot.attempt = 0 ∧ s.rejSlot.attempt = 0
  activeClaimMatchesTarget : (s.req.st = 1 ∨ s.req.st = 2) →
    s.claim.st = 2 ∧ s.claim.gen = s.req.tgen ∧
    s.deliv.srv ≠ 5 ∧ s.deliv.srv ≠ 6 ∧
    s.typedSlot.srv ≠ 3 ∧ s.resultSlot.srv ≠ 3 ∧ s.rejSlot.srv ≠ 3
  legacyCoupling : s.noteKind = .legacyReserved → s.deliv.srv = 2
  holderNoteFinal : s.noteKind = .holderNote →
    s.typedSlot.srv = 3 ∧ s.resultSlot.srv = 3 ∧ s.rejSlot.srv = 3
  rebuiltRevBound : ∀ k : SlotKind,
    (s.slot k).attempt ≠ 0 → (s.slot k).rebuilt = true →
    0 < s.expRev k ∧ s.expRev k < s.req.rev

theorem init_joint_inv (clP rqP wdP wrP : Params) : JointInv clP rqP wdP wrP initJoint where
  claimReach := .init
  reqReach := .init
  delivReach := .init
  typedReach := .init
  resultReach := .init
  rejReach := .init
  absentClean := fun _ => ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
  activeClaimMatchesTarget := by simp [initJoint]
  legacyCoupling := by simp [initJoint]
  holderNoteFinal := by simp [initJoint]
  rebuiltRevBound := fun k => by cases k <;> simp [JointState.slot, initJoint, initWar]

private theorem ite_some {c : Prop} [Decidable c] {α : Type} {a b : α}
    (h : (if c then some a else none) = some b) : c ∧ a = b := by
  split at h
  · exact ⟨‹_›, Option.some.inj h⟩
  · cases h

private theorem holderDoneRel_reach {wrP : Params} {w w' : WorkerAnswerReplay.War}
    (hr : Reachable WAR wrP (WorkerAnswerReplay.enc w))
    (h : holderDoneRel wrP w w') :
    Reachable WAR wrP (WorkerAnswerReplay.enc w') ∧ w'.srv = 3 ∧ w'.attempt = w.attempt ∧ w'.rebuilt = w.rebuilt := by
  unfold holderDoneRel at h
  split at h
  · have h' := h
    rw [WorkerAnswerReplay.step_holderDone] at h
    obtain ⟨_, hEq⟩ := ite_some h
    obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
    exact ⟨.step _ hr h', rfl, rfl, rfl⟩
  · rename_i hne
    have hw3 : w.srv = 3 := by omega
    subst h
    exact ⟨hr, hw3, rfl, rfl⟩

private theorem step_war_settleDrop_clears {wrP : Params} {w w' : WorkerAnswerReplay.War}
    (h : step WAR wrP (WorkerAnswerReplay.enc w) ⟨"settleDrop", []⟩ = some (WorkerAnswerReplay.enc w')) :
    w'.attempt = 0 ∧ w'.rebuilt = false ∧ w'.srv = w.srv := by
  rw [WorkerAnswerReplay.step_settleDrop] at h
  obtain ⟨_, hEq⟩ := ite_some h; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
  exact ⟨rfl, rfl, rfl⟩

private theorem step_war_sendOk_clears {wrP : Params} {w w' : WorkerAnswerReplay.War}
    (hr : Reachable WAR wrP (WorkerAnswerReplay.enc w))
    (h : step WAR wrP (WorkerAnswerReplay.enc w) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc w')) :
    w'.attempt = 0 ∧ w'.rebuilt = false ∧ (w.rebuilt = true → w'.srv = w.srv) := by
  obtain ⟨hcW, -⟩ := WorkerAnswerReplay.reachable_inv hr
  obtain ⟨y, hy, -, -, hsrv⟩ := WorkerAnswerReplay.shape hcW
  have := WorkerAnswerReplay.enc_inj hy; subst this
  rw [WorkerAnswerReplay.step_sendOk wrP w hsrv] at h
  obtain ⟨_, hEq⟩ := ite_some h; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
  exact ⟨rfl, rfl, fun hrb => by simp [hrb]⟩

private theorem step_war_rebuild_shape {wrP : Params} {w w' : WorkerAnswerReplay.War}
    (h : step WAR wrP (WorkerAnswerReplay.enc w) ⟨"rebuild", []⟩ = some (WorkerAnswerReplay.enc w')) :
    w'.srv = w.srv ∧ (w'.attempt = 1 ∨ w'.attempt = 0) := by
  rw [WorkerAnswerReplay.step_rebuild] at h
  obtain ⟨_, hEq⟩ := ite_some h; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
  refine ⟨rfl, ?_⟩
  by_cases h3 : w.srv = 3 <;> simp [h3]

private theorem step_war_restart_shape {wrP : Params} {w w' : WorkerAnswerReplay.War}
    (h : step WAR wrP (WorkerAnswerReplay.enc w) ⟨"workerRestart", []⟩ = some (WorkerAnswerReplay.enc w')) :
    w'.attempt = 0 ∧ w'.rebuilt = false ∧ w'.srv = w.srv := by
  rw [WorkerAnswerReplay.step_workerRestart] at h
  obtain rfl := WorkerAnswerReplay.enc_inj (Option.some.inj h).symm
  exact ⟨rfl, rfl, rfl⟩

/-- Shared helper for clearing a single slot `k` (`settleDrop`,
`workerSendRebuiltReceiptHit`, `workerSendRebuiltServerRefused`). -/
private theorem inv_on_slot_clear {clP rqP wdP wrP : Params} {s : JointState}
    (hi : JointInv clP rqP wdP wrP s) (k : SlotKind) {wr' : WorkerAnswerReplay.War}
    (hEx : s.req.st ≠ 0)
    (hReach : Reachable WAR wrP (WorkerAnswerReplay.enc wr'))
    (hA0 : wr'.attempt = 0) (hSrv : wr'.srv = (s.slot k).srv) :
    JointInv clP rqP wdP wrP (s.setSlot k wr' 0) := by
  cases k with
  | typed =>
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, hReach, hi.resultReach, hi.rejReach,
      fun h0 => absurd h0 hEx,
      fun h => by obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h; exact ⟨h1, h2, h3, h4, hSrv ▸ h5, h6, h7⟩,
      hi.legacyCoupling,
      fun h => by obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; exact ⟨hSrv ▸ h1, h2, h3⟩,
      fun j ha hr => by
        cases j
        · simp [JointState.setSlot, JointState.slot, hA0] at ha
        · exact hi.rebuiltRevBound .result ha hr
        · exact hi.rebuiltRevBound .rejection ha hr⟩
  | result =>
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, hi.typedReach, hReach, hi.rejReach,
      fun h0 => absurd h0 hEx,
      fun h => by obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h; exact ⟨h1, h2, h3, h4, h5, hSrv ▸ h6, h7⟩,
      hi.legacyCoupling,
      fun h => by obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; exact ⟨h1, hSrv ▸ h2, h3⟩,
      fun j ha hr => by
        cases j
        · exact hi.rebuiltRevBound .typed ha hr
        · simp [JointState.setSlot, JointState.slot, hA0] at ha
        · exact hi.rebuiltRevBound .rejection ha hr⟩
  | rejection =>
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, hi.typedReach, hi.resultReach, hReach,
      fun h0 => absurd h0 hEx,
      fun h => by obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h; exact ⟨h1, h2, h3, h4, h5, h6, hSrv ▸ h7⟩,
      hi.legacyCoupling,
      fun h => by obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; exact ⟨h1, h2, hSrv ▸ h3⟩,
      fun j ha hr => by
        cases j
        · exact hi.rebuiltRevBound .typed ha hr
        · exact hi.rebuiltRevBound .result ha hr
        · simp [JointState.setSlot, JointState.slot, hA0] at ha⟩

/-- Shared helper for delivery-only updates (`workerResume`, `abortBeforeMark`,
`markDelivered`, `typePrompt`) that keep `deliv.srv` intact. -/
private theorem inv_on_deliv_stage_only {clP rqP wdP wrP : Params} {s : JointState}
    (hi : JointInv clP rqP wdP wrP s) {wd' : WorkerDelivery.Wd}
    (hWdR : Reachable WD wdP (WorkerDelivery.enc wd')) (hSrv : wd'.srv = s.deliv.srv) :
    JointInv clP rqP wdP wrP { s with deliv := wd' } where
  claimReach := hi.claimReach
  reqReach := hi.reqReach
  delivReach := hWdR
  typedReach := hi.typedReach
  resultReach := hi.resultReach
  rejReach := hi.rejReach
  absentClean := fun h0 => by
    obtain ⟨h1, h2⟩ := hi.absentClean h0; exact ⟨hSrv ▸ h1, h2⟩
  activeClaimMatchesTarget := fun h => by
    obtain ⟨h1, h2, h3, h4, h5⟩ := hi.activeClaimMatchesTarget h
    exact ⟨h1, h2, hSrv ▸ h3, hSrv ▸ h4, h5⟩
  legacyCoupling := fun h => hSrv ▸ hi.legacyCoupling h
  holderNoteFinal := hi.holderNoteFinal
  rebuiltRevBound := hi.rebuiltRevBound

private theorem inv_on_holder_or_handoff {clP rqP wdP wrP : Params} {s : JointState}
    (hi : JointInv clP rqP wdP wrP s) {cl' : ServerClaim.Cl} {rq' : ServerRequest.Rq}
    {wd' : WorkerDelivery.Wd} {wt' wr' wj' : WorkerAnswerReplay.War}
    (hClR : Reachable SC clP (ServerClaim.enc cl'))
    (hRqR : Reachable SR rqP (ServerRequest.enc rq'))
    (hTerm : 3 ≤ rq'.st) (hRevLe : s.req.rev ≤ rq'.rev)
    (hWd : if s.deliv.srv ≠ 5 ∧ s.deliv.srv ≠ 6 then
        step WD wdP (WorkerDelivery.enc s.deliv) ⟨"holderFinish", []⟩ = some (WorkerDelivery.enc wd')
      else wd' = s.deliv)
    (hWt : holderDoneRel wrP s.typedSlot wt')
    (hWr : holderDoneRel wrP s.resultSlot wr')
    (hWj : holderDoneRel wrP s.rejSlot wj') :
    JointInv clP rqP wdP wrP { s with
      claim := cl', req := rq', deliv := wd',
      typedSlot := wt', resultSlot := wr', rejSlot := wj', noteKind := .holderNote } := by
  have hWdR : Reachable WD wdP (WorkerDelivery.enc wd') := by
    split at hWd
    · exact .step _ hi.delivReach hWd
    · subst hWd; exact hi.delivReach
  obtain ⟨htR, ht3, htA, htReb⟩ := holderDoneRel_reach hi.typedReach hWt
  obtain ⟨hrR, hr3, hrA, hrReb⟩ := holderDoneRel_reach hi.resultReach hWr
  obtain ⟨hjR, hj3, hjA, hjReb⟩ := holderDoneRel_reach hi.rejReach hWj
  exact {
    claimReach := hClR, reqReach := hRqR, delivReach := hWdR,
    typedReach := htR, resultReach := hrR, rejReach := hjR,
    absentClean := fun h0 => by simp at h0; omega,
    activeClaimMatchesTarget := fun h => by simp at h; omega,
    legacyCoupling := by simp,
    holderNoteFinal := fun _ => ⟨ht3, hr3, hj3⟩,
    rebuiltRevBound := fun k ha hr => by
      cases k <;> simp only [JointState.slot, JointState.expRev] at ha hr ⊢
      · obtain ⟨h1, h2⟩ := hi.rebuiltRevBound .typed (htA ▸ ha) (htReb ▸ hr); exact ⟨h1, Nat.lt_of_lt_of_le h2 hRevLe⟩
      · obtain ⟨h1, h2⟩ := hi.rebuiltRevBound .result (hrA ▸ ha) (hrReb ▸ hr); exact ⟨h1, Nat.lt_of_lt_of_le h2 hRevLe⟩
      · obtain ⟨h1, h2⟩ := hi.rebuiltRevBound .rejection (hjA ▸ ha) (hjReb ▸ hr); exact ⟨h1, Nat.lt_of_lt_of_le h2 hRevLe⟩
  }

theorem step_joint_inv {clP rqP wdP wrP : Params} {s s' : JointState}
    (hi : JointInv clP rqP wdP wrP s)
    (hs : JointStep clP rqP wdP wrP s s') : JointInv clP rqP wdP wrP s' := by
  have hReqConf := reachable_conforms ServerRequest.wellTyped hi.reqReach
  obtain ⟨yR, hyR, hstR, -, -, -⟩ := ServerRequest.shape hReqConf
  have := ServerRequest.enc_inj hyR; subst this
  obtain ⟨hcD, -⟩ := WorkerDelivery.reachable_inv hi.delivReach
  obtain ⟨yD, hyD, -, htcD⟩ := WorkerDelivery.shape hcD
  have := WorkerDelivery.enc_inj hyD; subst this
  obtain ⟨hcWT, -⟩ := WorkerAnswerReplay.reachable_inv hi.typedReach
  obtain ⟨yWT, hyWT, -, -, hsrvWT⟩ := WorkerAnswerReplay.shape hcWT
  have := WorkerAnswerReplay.enc_inj hyWT; subst this
  obtain ⟨hcWR, -⟩ := WorkerAnswerReplay.reachable_inv hi.resultReach
  obtain ⟨yWR, hyWR, -, -, hsrvWR⟩ := WorkerAnswerReplay.shape hcWR
  have := WorkerAnswerReplay.enc_inj hyWR; subst this
  obtain ⟨hcWJ, -⟩ := WorkerAnswerReplay.reachable_inv hi.rejReach
  obtain ⟨yWJ, hyWJ, -, -, hsrvWJ⟩ := WorkerAnswerReplay.shape hcWJ
  have := WorkerAnswerReplay.enc_inj hyWJ; subst this
  have hAnswerAct : ∀ {ex rq'},
      step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV ex, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq') → s.req.st = 1 ∨ s.req.st = 2 := by
    intro ex rq' hRq
    rw [ServerRequest.step_answer] at hRq
    obtain ⟨hC, -⟩ := ite_some hRq
    have hNe0 := hC.2.2.2.2.2.1.2.2.1
    have hNe5 := hC.2.2.2.2.2.1.2.2.2.2.1
    have hNotSet := hC.2.2.2.2.2.2.2
    omega
  cases hs with
  | claimTask hNoReq hCl =>
    exact {
      claimReach := .step _ hi.claimReach hCl, reqReach := hi.reqReach, delivReach := hi.delivReach,
      typedReach := hi.typedReach, resultReach := hi.resultReach, rejReach := hi.rejReach,
      absentClean := hi.absentClean,
      activeClaimMatchesTarget := fun h => by simp at h; omega,
      legacyCoupling := hi.legacyCoupling, holderNoteFinal := hi.holderNoteFinal,
      rebuiltRevBound := hi.rebuiltRevBound
    }
  | createRequest prop inRev hStand hRq =>
    have hRq' := hRq
    rw [ServerClaim.step_standing] at hStand
    obtain ⟨hStC, -⟩ := ite_some hStand
    have hClAct : s.claim.st = 2 := hStC.2.1
    rw [ServerRequest.step_create] at hRq
    obtain ⟨hCrC, hCrEq⟩ := ite_some hRq
    obtain rfl := ServerRequest.enc_inj hCrEq.symm
    obtain ⟨-, -, -, hSt0, -⟩ := hCrC
    obtain ⟨hd0, ht0, hr0, hj0, -, hta0, hra0, hja0⟩ := hi.absentClean hSt0
    exact {
      claimReach := hi.claimReach, reqReach := .step _ hi.reqReach hRq', delivReach := hi.delivReach,
      typedReach := hi.typedReach, resultReach := hi.resultReach, rejReach := hi.rejReach,
      absentClean := by simp,
      activeClaimMatchesTarget := fun _ => by simp [hClAct, hd0, ht0, hr0, hj0],
      legacyCoupling := by simp, holderNoteFinal := by simp,
      rebuiltRevBound := fun k ha => by cases k <;> simp [JointState.slot, hta0, hra0, hja0] at ha
    }
  | seedLegacyReservation _ hRq hWd _ _ =>
    have hAct := hAnswerAct hRq
    obtain ⟨hCs, hCg, -, -, hTs, hRs, hJs⟩ := hi.activeClaimMatchesTarget hAct
    have hWd' := hWd; rw [WorkerDelivery.step_seedLegacy] at hWd
    obtain ⟨_, hWdEq⟩ := ite_some hWd; obtain rfl := WorkerDelivery.enc_inj hWdEq.symm
    obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
    exact {
      claimReach := hi.claimReach, reqReach := .step _ hi.reqReach hRq, delivReach := .step _ hi.delivReach hWd',
      typedReach := hi.typedReach, resultReach := hi.resultReach, rejReach := hi.rejReach,
      absentClean := by simp,
      activeClaimMatchesTarget := fun _ => ⟨hCs, hCg, by simp, by simp, hTs, hRs, hJs⟩,
      legacyCoupling := fun _ => rfl, holderNoteFinal := by simp,
      rebuiltRevBound := fun k ha hr => by
        obtain ⟨h1, h2⟩ := hi.rebuiltRevBound k ha hr; exact ⟨h1, Nat.lt_succ_of_lt h2⟩
    }
  | workerReserve _ _ _ hRq hWd =>
    have hAct := hAnswerAct hRq
    obtain ⟨hCs, hCg, -, -, hTs, hRs, hJs⟩ := hi.activeClaimMatchesTarget hAct
    have hWd' := hWd; rw [WorkerDelivery.step_reserve] at hWd
    obtain ⟨_, hWdEq⟩ := ite_some hWd; obtain rfl := WorkerDelivery.enc_inj hWdEq.symm
    obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
    exact {
      claimReach := hi.claimReach, reqReach := .step _ hi.reqReach hRq, delivReach := .step _ hi.delivReach hWd',
      typedReach := hi.typedReach, resultReach := hi.resultReach, rejReach := hi.rejReach,
      absentClean := by simp,
      activeClaimMatchesTarget := fun _ => ⟨hCs, hCg, by simp, by simp, hTs, hRs, hJs⟩,
      legacyCoupling := by simp, holderNoteFinal := by simp,
      rebuiltRevBound := fun k ha hr => by
        obtain ⟨h1, h2⟩ := hi.rebuiltRevBound k ha hr; exact ⟨h1, Nat.lt_succ_of_lt h2⟩
    }
  | workerResume _ _ _ _ _ hWd =>
    have hWd' := hWd; rw [WorkerDelivery.step_resume] at hWd
    obtain ⟨_, hEq⟩ := ite_some hWd; obtain rfl := WorkerDelivery.enc_inj hEq.symm
    exact inv_on_deliv_stage_only hi (.step _ hi.delivReach hWd') rfl
  | workerAbortBeforeMark _ hWd =>
    have hWd' := hWd; rw [WorkerDelivery.step_abortBeforeMark] at hWd
    obtain ⟨_, hEq⟩ := ite_some hWd; obtain rfl := WorkerDelivery.enc_inj hEq.symm
    exact inv_on_deliv_stage_only hi (.step _ hi.delivReach hWd') rfl
  | workerMarkDelivered _ hWd =>
    have hWd' := hWd; rw [WorkerDelivery.step_markDelivered] at hWd
    obtain ⟨_, hEq⟩ := ite_some hWd; obtain rfl := WorkerDelivery.enc_inj hEq.symm
    exact inv_on_deliv_stage_only hi (.step _ hi.delivReach hWd') rfl
  | workerTypePrompt ok _ hWd =>
    have hWd' := hWd; rw [WorkerDelivery.step_typePrompt wdP s.deliv ok] at hWd
    obtain ⟨_, hEq⟩ := ite_some hWd; obtain rfl := WorkerDelivery.enc_inj hEq.symm
    exact inv_on_deliv_stage_only hi (.step _ hi.delivReach hWd') rfl
  | workerSubmitTyped hEx _ hWr =>
    have hWr' := hWr; rw [WorkerAnswerReplay.step_submit wrP s.typedSlot 0 (by decide)] at hWr
    obtain ⟨_, hEq⟩ := ite_some hWr; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, .step _ hi.typedReach hWr', hi.resultReach, hi.rejReach,
      fun h0 => absurd h0 hEx, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.holderNoteFinal,
      fun k ha hr => by cases k with | typed => simp [JointState.slot] at hr | result => exact hi.rebuiltRevBound .result ha hr | rejection => exact hi.rebuiltRevBound .rejection ha hr⟩
  | workerSendTypedOk hFresh _ _ _ hRq hWd hWr =>
    have hAct := hAnswerAct hRq
    obtain ⟨hCs, hCg, -, -, hTs, hRs, hJs⟩ := hi.activeClaimMatchesTarget hAct
    have hWd' := hWd; have hWr' := hWr
    rw [WorkerDelivery.step_recordTyped] at hWd
    obtain ⟨_, hWdEq⟩ := ite_some hWd; obtain rfl := WorkerDelivery.enc_inj hWdEq.symm
    rw [WorkerAnswerReplay.step_sendOk wrP s.typedSlot hsrvWT] at hWr
    obtain ⟨_, hWrEq⟩ := ite_some hWr; obtain rfl := WorkerAnswerReplay.enc_inj hWrEq.symm
    obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
    exact ⟨hi.claimReach, .step _ hi.reqReach hRq, .step _ hi.delivReach hWd', .step _ hi.typedReach hWr', hi.resultReach, hi.rejReach,
      by simp, fun _ => ⟨hCs, hCg, by simp, by simp, by simp [hFresh.1, hFresh.2]; exact hTs, hRs, hJs⟩, by simp, by simp,
      fun k ha hr => by
        cases k <;> simp only [JointState.slot, JointState.expRev] at ha hr ⊢
        · simp at ha
        · obtain ⟨h1, h2⟩ := hi.rebuiltRevBound .result ha hr; exact ⟨h1, Nat.lt_succ_of_lt h2⟩
        · obtain ⟨h1, h2⟩ := hi.rebuiltRevBound .rejection ha hr; exact ⟨h1, Nat.lt_succ_of_lt h2⟩⟩
  | workerSubmitAck hEx _ hWr =>
    have hWr' := hWr; rw [WorkerAnswerReplay.step_submit wrP s.resultSlot 1 (by decide)] at hWr
    obtain ⟨_, hEq⟩ := ite_some hWr; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, hi.typedReach, .step _ hi.resultReach hWr', hi.rejReach,
      fun h0 => absurd h0 hEx, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.holderNoteFinal,
      fun k ha hr => by cases k with | typed => exact hi.rebuiltRevBound .typed ha hr | result => simp [JointState.slot] at hr | rejection => exact hi.rebuiltRevBound .rejection ha hr⟩
  | workerSendAckOk hFresh _ _ _ hRq hWd hWr =>
    have hAct := hAnswerAct hRq
    obtain ⟨hCs, hCg, -, -, hTs, _, hJs⟩ := hi.activeClaimMatchesTarget hAct
    have hWd' := hWd; have hWr' := hWr
    rw [WorkerDelivery.step_recordAck] at hWd
    obtain ⟨_, hWdEq⟩ := ite_some hWd; obtain rfl := WorkerDelivery.enc_inj hWdEq.symm
    rw [WorkerAnswerReplay.step_sendOk wrP s.resultSlot hsrvWR] at hWr
    obtain ⟨_, hWrEq⟩ := ite_some hWr; obtain rfl := WorkerAnswerReplay.enc_inj hWrEq.symm
    obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
    exact ⟨hi.claimReach, .step _ hi.reqReach hRq, .step _ hi.delivReach hWd', hi.typedReach, .step _ hi.resultReach hWr', hi.rejReach,
      by simp, fun _ => ⟨hCs, hCg, by simp, by simp, hTs, by simp [hFresh.1, hFresh.2], hJs⟩, by simp, by simp,
      fun k ha hr => by
        cases k <;> simp only [JointState.slot, JointState.expRev] at ha hr ⊢
        · obtain ⟨h1, h2⟩ := hi.rebuiltRevBound .typed ha hr; exact ⟨h1, Nat.lt_succ_of_lt h2⟩
        · simp at ha
        · obtain ⟨h1, h2⟩ := hi.rebuiltRevBound .rejection ha hr; exact ⟨h1, Nat.lt_succ_of_lt h2⟩⟩
  | workerAckRevConflictFallback hEx _ _ _ _ hWr =>
    have hWr' := hWr; rw [WorkerAnswerReplay.step_sendRevConflict] at hWr
    obtain ⟨hC, hEq⟩ := ite_some hWr; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, hi.typedReach, .step _ hi.resultReach hWr', hi.rejReach,
      fun h0 => absurd h0 hEx, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.holderNoteFinal,
      fun k ha hr => by cases k with | typed => exact hi.rebuiltRevBound .typed ha hr | result => simp [JointState.slot, hC.2.2.1] at hr | rejection => exact hi.rebuiltRevBound .rejection ha hr⟩
  | workerFallbackResolve hEx hWr =>
    have hWr' := hWr; rw [WorkerAnswerReplay.step_fallbackResolve] at hWr
    obtain ⟨hAtt2, hEq⟩ := ite_some hWr; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
    obtain ⟨-, hP⟩ := WorkerAnswerReplay.reachable_inv hi.resultReach
    have hNotReb : s.resultSlot.rebuilt = false := (hP s.resultSlot rfl).fbWaitInv hAtt2 |>.2.1
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, hi.typedReach, .step _ hi.resultReach hWr', hi.rejReach,
      fun h0 => absurd h0 hEx, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.holderNoteFinal,
      fun k ha hr => by cases k with | typed => exact hi.rebuiltRevBound .typed ha hr | result => simp [JointState.slot, hNotReb] at hr | rejection => exact hi.rebuiltRevBound .rejection ha hr⟩
  | workerSubmitRejection hProp _ _ hWr =>
    have hWr' := hWr; rw [WorkerAnswerReplay.step_submit wrP s.rejSlot 2 (by decide)] at hWr
    obtain ⟨_, hEq⟩ := ite_some hWr; obtain rfl := WorkerAnswerReplay.enc_inj hEq.symm
    have hEx : s.req.st ≠ 0 := by rcases hProp.2 with h | h <;> omega
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, hi.typedReach, hi.resultReach, .step _ hi.rejReach hWr',
      fun h0 => absurd h0 hEx, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.holderNoteFinal,
      fun k ha hr => by cases k with | typed => exact hi.rebuiltRevBound .typed ha hr | result => exact hi.rebuiltRevBound .result ha hr | rejection => simp [JointState.slot] at hr⟩
  | workerSendRejectionOk _ _ hRq hWd hWr =>
    have hWr' := hWr
    have hWdR := hWd.elim (Reachable.step _ hi.delivReach) (Reachable.step _ hi.delivReach)
    obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
    rw [WorkerAnswerReplay.step_sendOk wrP s.rejSlot hsrvWJ] at hWr
    obtain ⟨_, hWrEq⟩ := ite_some hWr; obtain rfl := WorkerAnswerReplay.enc_inj hWrEq.symm
    exact ⟨hi.claimReach, .step _ hi.reqReach hRq, hWdR, hi.typedReach, hi.resultReach, .step _ hi.rejReach hWr',
      by simp, by simp, by simp, by simp,
      fun k ha hr => by
        cases k <;> simp only [JointState.slot, JointState.expRev] at ha hr ⊢
        · obtain ⟨h1, h2⟩ := hi.rebuiltRevBound .typed ha hr; exact ⟨h1, Nat.lt_succ_of_lt h2⟩
        · obtain ⟨h1, h2⟩ := hi.rebuiltRevBound .result ha hr; exact ⟨h1, Nat.lt_succ_of_lt h2⟩
        · simp at ha⟩
  | workerSettleDrop k hEx hWr =>
    obtain ⟨hA0, -, hSrv⟩ := step_war_settleDrop_clears hWr
    exact inv_on_slot_clear hi k hEx (by
      cases k
      · exact .step _ hi.typedReach hWr
      · exact .step _ hi.resultReach hWr
      · exact .step _ hi.rejReach hWr) hA0 hSrv
  | workerRestart hWd hWt hWr hWj =>
    have hWd' := hWd; rw [WorkerDelivery.step_workerRestart] at hWd
    obtain rfl := WorkerDelivery.enc_inj (Option.some.inj hWd).symm
    obtain ⟨htA, -, htS⟩ := step_war_restart_shape hWt
    obtain ⟨hrA, -, hrS⟩ := step_war_restart_shape hWr
    obtain ⟨hjA, -, hjS⟩ := step_war_restart_shape hWj
    exact {
      claimReach := hi.claimReach, reqReach := hi.reqReach, delivReach := .step _ hi.delivReach hWd',
      typedReach := .step _ hi.typedReach hWt, resultReach := .step _ hi.resultReach hWr, rejReach := .step _ hi.rejReach hWj,
      absentClean := fun h0 => by
        obtain ⟨hd, ht, hr, hj, hn, -, -, -⟩ := hi.absentClean h0
        exact ⟨hd, htS ▸ ht, hrS ▸ hr, hjS ▸ hj, hn, htA, hrA, hjA⟩,
      activeClaimMatchesTarget := fun h => by
        obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h
        exact ⟨h1, h2, h3, h4, htS ▸ h5, hrS ▸ h6, hjS ▸ h7⟩,
      legacyCoupling := hi.legacyCoupling,
      holderNoteFinal := fun h => by
        obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; exact ⟨htS ▸ h1, hrS ▸ h2, hjS ▸ h3⟩,
      rebuiltRevBound := fun k ha => by cases k <;> simp [JointState.slot, htA, hrA, hjA] at ha
    }
  | workerRebuildTypedOnly _ hNote _ _ hWt =>
    obtain ⟨htS, htAtt⟩ := step_war_rebuild_shape hWt
    exact {
      claimReach := hi.claimReach, reqReach := hi.reqReach, delivReach := hi.delivReach,
      typedReach := .step _ hi.typedReach hWt, resultReach := hi.resultReach, rejReach := hi.rejReach,
      absentClean := fun h0 => by simp at h0; have := hNote.2.1; omega,
      activeClaimMatchesTarget := fun h => by
        obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h
        exact ⟨h1, h2, h3, h4, htS ▸ h5, h6, h7⟩,
      legacyCoupling := hi.legacyCoupling,
      holderNoteFinal := fun h => by obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; exact ⟨htS ▸ h1, h2, h3⟩,
      rebuiltRevBound := fun k ha hr => by
        cases k
        · rcases htAtt with h1 | h0
          · simp [JointState.expRev, h1]; have := hNote.2.2; omega
          · simp [JointState.slot, h0] at ha
        · exact hi.rebuiltRevBound .result ha hr
        · exact hi.rebuiltRevBound .rejection ha hr
    }
  | workerRebuildAckedRev2 _ hNote _ _ hWr =>
    obtain ⟨hrS, hrAtt⟩ := step_war_rebuild_shape hWr
    exact {
      claimReach := hi.claimReach, reqReach := hi.reqReach, delivReach := hi.delivReach,
      typedReach := hi.typedReach, resultReach := .step _ hi.resultReach hWr, rejReach := hi.rejReach,
      absentClean := fun h0 => by simp at h0; have := hNote.2.1; omega,
      activeClaimMatchesTarget := fun h => by
        obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h
        exact ⟨h1, h2, h3, h4, h5, hrS ▸ h6, h7⟩,
      legacyCoupling := hi.legacyCoupling,
      holderNoteFinal := fun h => by obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; exact ⟨h1, hrS ▸ h2, h3⟩,
      rebuiltRevBound := fun k ha hr => by
        cases k
        · exact hi.rebuiltRevBound .typed ha hr
        · rcases hrAtt with h1 | h0
          · simp [JointState.expRev, h1, hNote.2.2]
          · simp [JointState.slot, h0] at ha
        · exact hi.rebuiltRevBound .rejection ha hr
    }
  | workerRebuildAckedRevGe3 _ hNote _ _ hWt hWr =>
    obtain ⟨htS, htAtt⟩ := step_war_rebuild_shape hWt
    obtain ⟨hrS, hrAtt⟩ := step_war_rebuild_shape hWr
    exact {
      claimReach := hi.claimReach, reqReach := hi.reqReach, delivReach := hi.delivReach,
      typedReach := .step _ hi.typedReach hWt, resultReach := .step _ hi.resultReach hWr, rejReach := hi.rejReach,
      absentClean := fun h0 => by simp at h0; have := hNote.2.1; omega,
      activeClaimMatchesTarget := fun h => by
        obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h
        exact ⟨h1, h2, h3, h4, htS ▸ h5, hrS ▸ h6, h7⟩,
      legacyCoupling := hi.legacyCoupling,
      holderNoteFinal := fun h => by obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; exact ⟨htS ▸ h1, hrS ▸ h2, h3⟩,
      rebuiltRevBound := fun k ha hr => by
        cases k
        · rcases htAtt with h1 | h0
          · simp [JointState.expRev, h1]; have := hNote.2.2; omega
          · simp [JointState.slot, h0] at ha
        · rcases hrAtt with h1 | h0
          · simp [JointState.expRev, h1]; have := hNote.2.2; omega
          · simp [JointState.slot, h0] at ha
        · exact hi.rebuiltRevBound .rejection ha hr
    }
  | workerRebuildRejected _ hNote _ _ hWj =>
    obtain ⟨hjS, hjAtt⟩ := step_war_rebuild_shape hWj
    exact {
      claimReach := hi.claimReach, reqReach := hi.reqReach, delivReach := hi.delivReach,
      typedReach := hi.typedReach, resultReach := hi.resultReach, rejReach := .step _ hi.rejReach hWj,
      absentClean := fun h0 => by simp at h0; have := hNote.2.1; omega,
      activeClaimMatchesTarget := fun h => by
        obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h
        exact ⟨h1, h2, h3, h4, h5, h6, hjS ▸ h7⟩,
      legacyCoupling := hi.legacyCoupling,
      holderNoteFinal := fun h => by obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; exact ⟨h1, h2, hjS ▸ h3⟩,
      rebuiltRevBound := fun k ha hr => by
        cases k
        · exact hi.rebuiltRevBound .typed ha hr
        · exact hi.rebuiltRevBound .result ha hr
        · rcases hjAtt with h1 | h0
          · simp [JointState.expRev, h1]; have := hNote.2.2; omega
          · simp [JointState.slot, h0] at ha
    }
  | workerRebuildNone _ =>
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, hi.typedReach, hi.resultReach, hi.rejReach,
      hi.absentClean, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.holderNoteFinal, hi.rebuiltRevBound⟩
  | workerSendRebuiltReceiptHit k hEx hReb _ _ _ hWr =>
    have hSlotR : Reachable WAR wrP (WorkerAnswerReplay.enc (s.slot k)) := by
      cases k; exact hi.typedReach; exact hi.resultReach; exact hi.rejReach
    obtain ⟨hA0, -, hSrvFn⟩ := step_war_sendOk_clears hSlotR hWr
    exact inv_on_slot_clear hi k hEx (.step _ hSlotR hWr) hA0 (hSrvFn hReb.1)
  | workerSendRebuiltServerRefused k _ hEx _ _ _ _ _ _ _ hWr =>
    have hSlotR : Reachable WAR wrP (WorkerAnswerReplay.enc (s.slot k)) := by
      cases k; exact hi.typedReach; exact hi.resultReach; exact hi.rejReach
    obtain ⟨hA0, -, hSrv⟩ := step_war_settleDrop_clears hWr
    exact inv_on_slot_clear hi k hEx (.step _ hSlotR hWr) hA0 hSrv
  | holderAnswerTerminal ans hAns _ hRq hWd hWt hWr hWj =>
    obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
    exact inv_on_holder_or_handoff hi hi.claimReach (.step _ hi.reqReach hRq)
      (by rcases hAns with rfl | rfl <;> simp) (by simp) hWd hWt hWr hWj
  | leaseExpire hCl =>
    have hCl' := hCl; rw [ServerClaim.step_expire] at hCl
    obtain ⟨_, hEq⟩ := ite_some hCl; obtain rfl := ServerClaim.enc_inj hEq.symm
    exact ⟨.step _ hi.claimReach hCl', hi.reqReach, hi.delivReach, hi.typedReach, hi.resultReach, hi.rejReach,
      hi.absentClean, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.holderNoteFinal, hi.rebuiltRevBound⟩
  | handoffSupersede hCl hRq hWd hWt hWr hWj =>
    obtain rfl := ServerRequest.enc_inj (ServerRequest.supersede_result _ _ _ hRq).symm
    exact inv_on_holder_or_handoff hi (.step _ hi.claimReach hCl) (.step _ hi.reqReach hRq)
      (by simp) (by simp) hWd hWt hWr hWj

theorem path_joint_inv {clP rqP wdP wrP : Params} {s s' : JointState}
    (hi : JointInv clP rqP wdP wrP s)
    (hp : Path (JointStep clP rqP wdP wrP) s s') : JointInv clP rqP wdP wrP s' := by
  induction hp with
  | nil _ => exact hi
  | cons hs _ ih => exact ih (step_joint_inv hi hs)

theorem reachable_joint_inv {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s) : JointInv clP rqP wdP wrP s :=
  path_joint_inv (init_joint_inv clP rqP wdP wrP) hp

end KanderFormal.Proofs.WorkerRequestProgress
