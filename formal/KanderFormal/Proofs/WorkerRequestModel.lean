import KanderFormal.Proofs.ServerClaim
import KanderFormal.Proofs.ServerRequest
import KanderFormal.Proofs.WorkerDelivery
import KanderFormal.Proofs.WorkerAnswerReplay
import KanderFormal.Proofs.WorkerGuards

/-!
Joint transition model and safety invariant declaration for `ServerClaim` ×
`ServerRequest` × `WorkerDelivery` × per-kind `WorkerAnswerReplay` slots
(`typed`, `result`, `rejection`) × `WorkerGuards` (`internal/server/requests.go`,
`internal/worker/{deliver,ack,answer_replay}.go`).

Key production properties faithfully modeled:
- Each per-kind slot (`typedSlot`, `resultSlot`, `rejSlot`) tracks its
  `WorkerAnswerReplay` state, carried `ExpectedRevision`, frozen idempotency key
  class (`ReceiptKeyKind`: `.contentKey` vs `.randomKey`), and retention flag.
- Each per-kind server receipt (`typedReceipt`, `resultReceipt`, `rejReceipt`)
  tracks `(keyKind, expRev, retained)`. `receiptHit` requires a retained receipt
  whose non-empty `keyKind` AND `expRev` match the open attempt.
- NO unguarded `workerSettleDrop`: every slot cleanup requires a real production
  trigger (`answer_replay.go:190-288`):
  1. Server receipt hit (`workerSendRebuiltReceiptHit` / `workerReplayReceiptHit`),
  2. Receipt miss (`¬receiptHit`) + direct `ServerRequest` refusal (`step SR = none`)
     classified by `WorkerGuards` as `dropRefused` (`workerSendRebuiltServerRefused`
     / `workerDropOnTerminalServerRefusal`) or `fallback` + `workerFallbackResolve`,
  3. Retention expiry (`workerClockAdvanceRetention` + `workerAbandonExpired`), or
  4. Ended/superseded claim (`workerForgetOnClaimEnded`).
- Unconfirmed commit with lost reply (`workerSendTypedLostReply`,
  `workerSendAckLostReply`) leaves `WorkerDelivery` unconfirmed while recording
  the server commit and receipt; `workerFallbackResolve` observes live server
  `typedNote` and advances `WorkerDelivery` via `recordTyped` before `recordAck`.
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

/-- Revision bound for convergence. We trust the Lean kernel and audited standard axioms.
Atomic credential and board transactions and availability of a holder decision or
handoff remain operational assumptions. -/
structure ExternalTCB (rqP : Params) (rev : Nat) where
  revHeadroom : rev + 1 ≤ rqP "maxRev"

/-- Exact server-side note class carried on the collaboration request. -/
inductive ReqNoteKind where
  | none | reserved | legacyReserved | typed | acked | rejected | holderNote
  deriving DecidableEq, Repr

/-- Per-kind key in `replayTable` (`answer_replay.go:70-79`). -/
inductive SlotKind where
  | typed | result | rejection
  deriving DecidableEq, Repr

def SlotKind.toNat : SlotKind → Nat
  | .typed => 0
  | .result => 1
  | .rejection => 2

/-- Idempotency key identity class (`contentKey`, `staleKey`, `expiredKey`, vs
legacy `randomKey`). -/
inductive ReceiptKeyKind where
  | none | contentKey | staleKey | expiredKey | randomKey
  deriving DecidableEq, Repr

/-- Server-side stored idempotency receipt for one answer kind. -/
structure SlotReceipt where
  keyKind : ReceiptKeyKind
  expRev : Nat
  retained : Bool
  deriving DecidableEq, Repr

/-- Per-kind worker replay slot state (`WorkerAnswerReplay` + frozen attempt metadata). -/
structure ReplaySlotState where
  war : WorkerAnswerReplay.War
  expRev : Nat
  keyKind : ReceiptKeyKind
  retentionDue : Bool
  deriving DecidableEq, Repr

/-- Joint state coupling `ServerClaim`, `ServerRequest`, `WorkerDelivery`,
`lastDeliveredRev`, three per-kind replay slots, three per-kind server receipts,
`tableRebuilt`, and `noteKind`. -/
structure JointState where
  claim : ServerClaim.Cl
  req : ServerRequest.Rq
  deliv : WorkerDelivery.Wd
  lastDeliveredRev : Nat
  typedSlot : ReplaySlotState
  resultSlot : ReplaySlotState
  rejSlot : ReplaySlotState
  typedReceipt : SlotReceipt
  resultReceipt : SlotReceipt
  rejReceipt : SlotReceipt
  tableRebuilt : Bool
  noteKind : ReqNoteKind

def initWar : WorkerAnswerReplay.War := ⟨0, 0, false, false, false, false, 0⟩
def initSlot : ReplaySlotState := ⟨initWar, 0, .none, false⟩
def emptyReceipt : SlotReceipt := ⟨.none, 0, false⟩

def initJoint : JointState where
  claim := ⟨false, 0, 0, false⟩
  req := ⟨0, 0, 0, false, 0⟩
  deliv := ⟨0, false, 0, 0⟩
  lastDeliveredRev := 0
  typedSlot := initSlot
  resultSlot := initSlot
  rejSlot := initSlot
  typedReceipt := emptyReceipt
  resultReceipt := emptyReceipt
  rejReceipt := emptyReceipt
  tableRebuilt := false
  noteKind := .none

def wgZero : WorkerGuards.Wg := ⟨0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0⟩

def JointState.slot (s : JointState) : SlotKind → ReplaySlotState
  | .typed => s.typedSlot
  | .result => s.resultSlot
  | .rejection => s.rejSlot

def JointState.receipt (s : JointState) : SlotKind → SlotReceipt
  | .typed => s.typedReceipt
  | .result => s.resultReceipt
  | .rejection => s.rejReceipt

def JointState.setSlot (s : JointState) (k : SlotKind) (rs : ReplaySlotState) : JointState :=
  match k with
  | .typed => { s with typedSlot := rs }
  | .result => { s with resultSlot := rs }
  | .rejection => { s with rejSlot := rs }

def JointState.setReceipt (s : JointState) (k : SlotKind) (rc : SlotReceipt) : JointState :=
  match k with
  | .typed => { s with typedReceipt := rc }
  | .result => { s with resultReceipt := rc }
  | .rejection => { s with rejReceipt := rc }

/-- Exact server idempotency receipt hit condition (`internal/server/requests.go`):
the receipt is retained, carries a non-empty key class matching the attempt's
frozen key class, and matches the attempt's frozen `ExpectedRevision`. -/
def receiptHit (s : JointState) (k : SlotKind) : Prop :=
  let rc := s.receipt k
  rc.retained = true ∧ rc.keyKind ≠ .none ∧
  rc.keyKind = (s.slot k).keyKind ∧ rc.expRev = (s.slot k).expRev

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

/-- Direct `ServerRequest` superseded fence theorem: when `rq.st = 5`
(`superseded`), BOTH `ServerRequest.answer` AND `ServerRequest.answerSame`
refuse (return `none`). -/
theorem serverRequest_refuses_superseded (rqP : Params) (rq : ServerRequest.Rq)
    (holder : Bool) (cgen ans expRev card : Nat) (sameNote window : Bool)
    (hSup : rq.st = 5) :
    step SR rqP (ServerRequest.enc rq)
      ⟨"answer", [boolV holder, natV cgen, enumV ans, natV expRev, boolV sameNote, boolV window, natV card]⟩ = none ∧
    step SR rqP (ServerRequest.enc rq)
      ⟨"answerSame", [boolV holder, natV cgen, enumV ans, natV expRev, boolV sameNote, boolV window, natV card]⟩ = none := by
  constructor
  · rw [ServerRequest.step_answer]; split
    · rename_i hc; have := hc.2.2.2.2.2.1.2.2.2.2.1; omega
    · rfl
  · rw [ServerRequest.step_answerSame]; split
    · rename_i hc; have := hc.2.2.2.2.1.2.2.2.2.1; omega
    · rfl

/-- Helper: step a slot to `holderFinal` if not already there. -/
def holderDoneRel (wrP : Params) (w w' : WorkerAnswerReplay.War) : Prop :=
  if w.srv ≠ 3 then step WAR wrP (WorkerAnswerReplay.enc w) ⟨"holderDone", []⟩ = some (WorkerAnswerReplay.enc w')
  else w' = w

/-- Helper: settle a non-rebuilt open attempt whose replay hit a stored server
receipt (`sendOk` while `srv = 0`, `settleDrop` if `srv ≠ 0`, e.g. holder
finished after the original commit so `holderFinal` is preserved). -/
def replayReceiptSlotRel (wrP : Params) (w w' : WorkerAnswerReplay.War) : Prop :=
  if w.srv = 0 then step WAR wrP (WorkerAnswerReplay.enc w) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc w')
  else step WAR wrP (WorkerAnswerReplay.enc w) ⟨"settleDrop", []⟩ = some (WorkerAnswerReplay.enc w')

/-- Helper: advance `WorkerDelivery` when a replayed receipt settles an
unconfirmed `typed`, `result`, or `rejection` commit. -/
def replayDelivRel (wdP : Params) (k : SlotKind) (wd wd' : WorkerDelivery.Wd) : Prop :=
  if k = .typed ∧ wd.stage = 3 ∧ wd.srv = 1 then
    step WD wdP (WorkerDelivery.enc wd) ⟨"recordTyped", []⟩ = some (WorkerDelivery.enc wd')
  else if k = .result ∧ wd.stage = 3 ∧ (wd.srv = 1 ∨ wd.srv = 3) then
    step WD wdP (WorkerDelivery.enc wd) ⟨"recordAck", []⟩ = some (WorkerDelivery.enc wd')
  else if k = .rejection ∧ (wd.srv = 0 ∨ wd.srv = 1) ∧ wd.delivered = false ∧ wd.stage = 0 then
    step WD wdP (WorkerDelivery.enc wd) ⟨"rejectProposal", []⟩ = some (WorkerDelivery.enc wd')
  else if k = .rejection ∧ wd.srv = 1 ∧ wd.delivered = false ∧ wd.stage = 1 then
    step WD wdP (WorkerDelivery.enc wd) ⟨"recheckReject", []⟩ = some (WorkerDelivery.enc wd')
  else wd' = wd

/-- Helper: advance `WorkerDelivery` via `recordTyped` when `fallBack` reads
the live server and observes an unconfirmed committed `typedNote`. -/
def fallbackDelivRel (wdP : Params) (nk : ReqNoteKind) (att : Nat) (wd wd' : WorkerDelivery.Wd) : Prop :=
  if att = 1 ∧ nk = .typed ∧ wd.srv = 1 ∧ wd.stage = 3 then
    step WD wdP (WorkerDelivery.enc wd) ⟨"recordTyped", []⟩ = some (WorkerDelivery.enc wd')
  else wd' = wd

/-- Atomic cross-component transition relation stepping `ServerClaim`,
`ServerRequest`, `WorkerDelivery`, per-kind `WorkerAnswerReplay` slots, and
`WorkerGuards` directly via `KanderFormal.step`. Every slot removal requires an
explicit production trigger (no unguarded `workerSettleDrop`). -/
inductive JointStep (clP rqP wdP wrP : Params) : JointState → JointState → Prop where
  | claimTask {s : JointState} {cl' : ServerClaim.Cl}
      (hNoReq : s.req.st = 0)
      (hCl : step SC clP (ServerClaim.enc s.claim) ⟨"claim", [boolV true]⟩ = some (ServerClaim.enc cl')) :
      JointStep clP rqP wdP wrP s { s with claim := cl' }
  /-- A note may first observe a server claim that predates the worker
  journal. Its generation is supplied by the selected task's service record. -/
  | createNote {s : JointState} {c : ServerClaim.Cl} {rq' : ServerRequest.Rq}
      (active : Reachable SC clP (ServerClaim.enc c))
      (hStand : step SC clP (ServerClaim.enc c) ⟨"standing", [natV c.gen]⟩ = some (ServerClaim.enc c))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"create", [boolV c.held, boolV true, natV c.gen, boolV false, natV 0]⟩ = some (ServerRequest.enc rq')) :
      JointStep clP rqP wdP wrP s { s with claim := c, req := rq', noteKind := .none }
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
      JointStep clP rqP wdP wrP s { s with req := rq', deliv := wd', lastDeliveredRev := rq'.rev, noteKind := .reserved }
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
      JointStep clP rqP wdP wrP s { s with deliv := wd', lastDeliveredRev := s.req.rev }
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
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.typedSlot.war) ⟨"submit", [enumV 0]⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with typedSlot := ⟨wr', s.lastDeliveredRev, .contentKey, false⟩ }
  | workerSendTypedOk {s : JointState} {rq' : ServerRequest.Rq} {wd' : WorkerDelivery.Wd}
      {wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hFresh : s.typedSlot.war.rebuilt = false ∧ s.typedSlot.war.openKind = 0)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"answerSendClassify", [boolV true, enumV 0, boolV true, enumV 0, boolV false]⟩ = some (WorkerGuards.enc wg1))
      (hClsV : wg1.send = 0)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV s.typedSlot.expRev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"recordTyped", []⟩ = some (WorkerDelivery.enc wd'))
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.typedSlot.war) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with
        req := rq', deliv := wd', lastDeliveredRev := rq'.rev,
        typedSlot := ⟨wr', 0, .none, false⟩,
        typedReceipt := ⟨s.typedSlot.keyKind, s.typedSlot.expRev, true⟩,
        noteKind := .typed }
  | workerSendTypedLostReply {s : JointState} {rq' : ServerRequest.Rq}
      (hFresh : s.typedSlot.war.rebuilt = false ∧ s.typedSlot.war.openKind = 0 ∧ s.typedSlot.war.attempt = 1)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV s.typedSlot.expRev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq')) :
      JointStep clP rqP wdP wrP s { s with
        req := rq',
        typedReceipt := ⟨s.typedSlot.keyKind, s.typedSlot.expRev, true⟩,
        noteKind := .typed }
  | workerSubmitAck {s : JointState} {wr' : WorkerAnswerReplay.War}
      (hExists : s.req.st ≠ 0)
      (hPr : s.deliv.stage = 3)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot.war) ⟨"submit", [enumV 1]⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with resultSlot := ⟨wr', s.lastDeliveredRev, .contentKey, false⟩ }
  | workerSendAckOk {s : JointState} {rq' : ServerRequest.Rq} {wd' : WorkerDelivery.Wd}
      {wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hFresh : s.resultSlot.war.rebuilt = false ∧ s.resultSlot.war.openKind = 1)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"answerSendClassify", [boolV true, enumV 0, boolV true, enumV 1, boolV false]⟩ = some (WorkerGuards.enc wg1))
      (hClsV : wg1.send = 0)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV s.resultSlot.expRev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"recordAck", []⟩ = some (WorkerDelivery.enc wd'))
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot.war) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with
        req := rq', deliv := wd',
        resultSlot := ⟨wr', 0, .none, false⟩,
        resultReceipt := ⟨s.resultSlot.keyKind, s.resultSlot.expRev, true⟩,
        noteKind := .acked }
  | workerSendAckLostReply {s : JointState} {rq' : ServerRequest.Rq}
      (hFresh : s.resultSlot.war.rebuilt = false ∧ s.resultSlot.war.openKind = 1 ∧ s.resultSlot.war.attempt = 1)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV s.resultSlot.expRev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq')) :
      JointStep clP rqP wdP wrP s { s with
        req := rq',
        resultReceipt := ⟨s.resultSlot.keyKind, s.resultSlot.expRev, true⟩,
        noteKind := .acked }
  | workerAckRevConflictFallback {s : JointState} {wr' : WorkerAnswerReplay.War} {wg1 wg2 : WorkerGuards.Wg}
      (hExists : s.req.st ≠ 0)
      (hNoHit : ¬receiptHit s .result)
      (hSrAnsNone : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV s.resultSlot.expRev, boolV false, boolV true, natV s.req.prev]⟩ = none)
      (hSrSameNone : step SR rqP (ServerRequest.enc s.req)
        ⟨"answerSame", [boolV true, natV s.claim.gen, enumV 2, natV s.resultSlot.expRev, boolV true, boolV true, natV s.req.prev]⟩ = none)
      (hRef : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"answerRefusalClassify", [boolV true, boolV false, enumV 0]⟩ = some (WorkerGuards.enc wg1))
      (hRefV : wg1.refusal = 1)
      (hCls : step WG wrP (WorkerGuards.enc wg1)
        ⟨"answerSendClassify", [boolV false, enumV 1, boolV true, enumV 1, boolV false]⟩ = some (WorkerGuards.enc wg2))
      (hClsV : wg2.send = 1)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot.war) ⟨"sendRevConflict", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with resultSlot := { s.resultSlot with war := wr' } }
  | workerFallbackResolve {s : JointState} {wd' : WorkerDelivery.Wd} {wr' : WorkerAnswerReplay.War}
      (hExists : s.req.st ≠ 0)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot.war) ⟨"fallbackResolve", []⟩ = some (WorkerAnswerReplay.enc wr'))
      (hWd : fallbackDelivRel wdP s.noteKind wr'.attempt s.deliv wd') :
      JointStep clP rqP wdP wrP s { s with
        deliv := wd',
        resultSlot :=
          if wr'.attempt = 1 then ⟨wr', s.req.rev, .contentKey, false⟩
          else ⟨wr', 0, .none, false⟩ }
  | workerSubmitRejection {s : JointState} (rejKey : ReceiptKeyKind) {wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hRejKey : rejKey = .staleKey ∨ rejKey = .expiredKey)
      (hProp : s.req.prop = true ∧ (s.req.st = 1 ∨ s.req.st = 2))
      (hUsab : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"proposalUsability", [boolV true, boolV false, boolV true, boolV true]⟩ = some (WorkerGuards.enc wg1))
      (hUsabV : wg1.proposal = 2)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.rejSlot.war) ⟨"submit", [enumV 2]⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with rejSlot := ⟨wr', s.req.rev, rejKey, false⟩ }
  | workerSendRejectionOk {s : JointState} {rq' : ServerRequest.Rq} {wd' : WorkerDelivery.Wd}
      {wt' wr' wj' : WorkerAnswerReplay.War}
      (hFresh : s.rejSlot.war.rebuilt = false ∧ s.rejSlot.war.openKind = 2)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 4, natV s.rejSlot.expRev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"rejectProposal", []⟩ = some (WorkerDelivery.enc wd') ∨
        step WD wdP (WorkerDelivery.enc s.deliv) ⟨"recheckReject", []⟩ = some (WorkerDelivery.enc wd'))
      (hWt : holderDoneRel wrP s.typedSlot.war wt')
      (hWr : holderDoneRel wrP s.resultSlot.war wr')
      (hWj : step WAR wrP (WorkerAnswerReplay.enc s.rejSlot.war) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc wj')) :
      JointStep clP rqP wdP wrP s { s with
        req := rq', deliv := wd',
        typedSlot := { s.typedSlot with war := wt' },
        resultSlot := { s.resultSlot with war := wr' },
        rejSlot := ⟨wj', 0, .none, false⟩,
        rejReceipt := ⟨s.rejSlot.keyKind, s.rejSlot.expRev, true⟩,
        noteKind := .rejected }
  | workerSendRejectionLostReply {s : JointState} {rq' : ServerRequest.Rq}
      {wt' wr' : WorkerAnswerReplay.War}
      (hFresh : s.rejSlot.war.rebuilt = false ∧ s.rejSlot.war.openKind = 2 ∧ s.rejSlot.war.attempt = 1)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 4, natV s.rejSlot.expRev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWt : holderDoneRel wrP s.typedSlot.war wt')
      (hWr : holderDoneRel wrP s.resultSlot.war wr') :
      JointStep clP rqP wdP wrP s { s with
        req := rq',
        typedSlot := { s.typedSlot with war := wt' },
        resultSlot := { s.resultSlot with war := wr' },
        rejReceipt := ⟨s.rejSlot.keyKind, s.rejSlot.expRev, true⟩,
        noteKind := .rejected }
  | legacyWorkerCommitTyped {s : JointState} {rq' : ServerRequest.Rq} {wd' : WorkerDelivery.Wd}
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV s.req.rev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"recordTyped", []⟩ = some (WorkerDelivery.enc wd')) :
      JointStep clP rqP wdP wrP s { s with
        req := rq', deliv := wd', lastDeliveredRev := rq'.rev,
        typedReceipt := ⟨.randomKey, s.req.rev, true⟩,
        noteKind := .typed }
  | legacyWorkerCommitAcked {s : JointState} {rq' : ServerRequest.Rq} {wd' : WorkerDelivery.Wd}
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV s.req.rev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"recordAck", []⟩ = some (WorkerDelivery.enc wd')) :
      JointStep clP rqP wdP wrP s { s with
        req := rq', deliv := wd',
        resultReceipt := ⟨.randomKey, s.req.rev, true⟩,
        noteKind := .acked }
  | serverEvictReceipt {s : JointState} (k : SlotKind) :
      JointStep clP rqP wdP wrP s (s.setReceipt k { s.receipt k with retained := false })
  | workerRestart {s : JointState} {wd' : WorkerDelivery.Wd} {wt' wr' wj' : WorkerAnswerReplay.War}
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"workerRestart", []⟩ = some (WorkerDelivery.enc wd'))
      (hWt : step WAR wrP (WorkerAnswerReplay.enc s.typedSlot.war) ⟨"workerRestart", []⟩ = some (WorkerAnswerReplay.enc wt'))
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot.war) ⟨"workerRestart", []⟩ = some (WorkerAnswerReplay.enc wr'))
      (hWj : step WAR wrP (WorkerAnswerReplay.enc s.rejSlot.war) ⟨"workerRestart", []⟩ = some (WorkerAnswerReplay.enc wj')) :
      JointStep clP rqP wdP wrP s { s with
        deliv := wd',
        typedSlot := ⟨wt', 0, .none, false⟩,
        resultSlot := ⟨wr', 0, .none, false⟩,
        rejSlot := ⟨wj', 0, .none, false⟩,
        tableRebuilt := false }
  | workerRebuildTypedOnly {s : JointState} {wt' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hNotReb : s.tableRebuilt = false)
      (hNote : s.noteKind = .typed ∧ s.req.st = 2 ∧ 2 ≤ s.req.rev)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"rebuildClassify", [boolV true, boolV true, enumV (if s.req.rev = 2 then 1 else 2), enumV 0, enumV 0]⟩ =
        some (WorkerGuards.enc wg1))
      (hAct : wg1.rebuild = 1)
      (hWt : step WAR wrP (WorkerAnswerReplay.enc s.typedSlot.war) ⟨"rebuild", []⟩ = some (WorkerAnswerReplay.enc wt')) :
      JointStep clP rqP wdP wrP s { s with
        typedSlot := if wt'.attempt = 1 then ⟨wt', s.req.rev - 1, .contentKey, false⟩ else ⟨wt', 0, .none, false⟩,
        tableRebuilt := true }
  | workerRebuildAckedRev2 {s : JointState} {wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hNotReb : s.tableRebuilt = false)
      (hNote : s.noteKind = .acked ∧ s.req.st = 2 ∧ s.req.rev = 2)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"rebuildClassify", [boolV true, boolV true, enumV 1, enumV 0, enumV 1]⟩ =
        some (WorkerGuards.enc wg1))
      (hAct : wg1.rebuild = 2)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot.war) ⟨"rebuild", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with
        resultSlot := if wr'.attempt = 1 then ⟨wr', 1, .contentKey, false⟩ else ⟨wr', 0, .none, false⟩,
        tableRebuilt := true }
  | workerRebuildAckedRevGe3 {s : JointState} {wt' wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hNotReb : s.tableRebuilt = false)
      (hNote : s.noteKind = .acked ∧ s.req.st = 2 ∧ 3 ≤ s.req.rev)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"rebuildClassify", [boolV true, boolV true, enumV 2, enumV 0, enumV 1]⟩ =
        some (WorkerGuards.enc wg1))
      (hAct : wg1.rebuild = 3)
      (hWt : step WAR wrP (WorkerAnswerReplay.enc s.typedSlot.war) ⟨"rebuild", []⟩ = some (WorkerAnswerReplay.enc wt'))
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.resultSlot.war) ⟨"rebuild", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with
        typedSlot := if wt'.attempt = 1 then ⟨wt', s.req.rev - 2, .contentKey, false⟩ else ⟨wt', 0, .none, false⟩,
        resultSlot := if wr'.attempt = 1 then ⟨wr', s.req.rev - 1, .contentKey, false⟩ else ⟨wr', 0, .none, false⟩,
        tableRebuilt := true }
  | workerRebuildRejected {s : JointState} (rejKey : ReceiptKeyKind) {wj' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hNotReb : s.tableRebuilt = false)
      (hNote : s.noteKind = .rejected ∧ s.req.st = 4 ∧ 2 ≤ s.req.rev)
      (hRejKey : rejKey = .staleKey ∨ rejKey = .expiredKey)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"rebuildClassify", [boolV true, boolV true, enumV (if s.req.rev = 2 then 1 else 2), enumV 1, enumV (if rejKey = .staleKey then 2 else 3)]⟩ =
        some (WorkerGuards.enc wg1))
      (hAct : wg1.rebuild = (if rejKey = .staleKey then 4 else 5))
      (hWj : step WAR wrP (WorkerAnswerReplay.enc s.rejSlot.war) ⟨"rebuild", []⟩ = some (WorkerAnswerReplay.enc wj')) :
      JointStep clP rqP wdP wrP s { s with
        rejSlot := if wj'.attempt = 1 then ⟨wj', s.req.rev - 1, rejKey, false⟩ else ⟨wj', 0, .none, false⟩,
        tableRebuilt := true }
  | workerRebuildNone {s : JointState}
      (hNotReb : s.tableRebuilt = false) :
      JointStep clP rqP wdP wrP s { s with tableRebuilt := true }
  | workerSendRebuiltReceiptHit {s : JointState} (k : SlotKind) {wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hExists : s.req.st ≠ 0)
      (hReb : (s.slot k).war.rebuilt = true ∧ (s.slot k).war.attempt = 1)
      (hHit : receiptHit s k)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"answerSendClassify", [boolV true, enumV 0, boolV true, enumV k.toNat, boolV true]⟩ = some (WorkerGuards.enc wg1))
      (hOk : wg1.send = 0)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc (s.slot k).war) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s (s.setSlot k ⟨wr', 0, .none, false⟩)
  | workerReplayReceiptHit {s : JointState} (k : SlotKind) {wd' : WorkerDelivery.Wd}
      {wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hExists : s.req.st ≠ 0)
      (hFresh : (s.slot k).war.rebuilt = false ∧ (s.slot k).war.attempt = 1)
      (hHit : receiptHit s k)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"answerSendClassify", [boolV true, enumV 0, boolV true, enumV k.toNat, boolV false]⟩ = some (WorkerGuards.enc wg1))
      (hOk : wg1.send = 0)
      (hWd : replayDelivRel wdP k s.deliv wd')
      (hWr : replayReceiptSlotRel wrP (s.slot k).war wr') :
      JointStep clP rqP wdP wrP s ({ s with deliv := wd' }.setSlot k ⟨wr', 0, .none, false⟩)
  | workerSendRebuiltServerRefused {s : JointState} (k : SlotKind) (ans : Nat)
      {wr' : WorkerAnswerReplay.War} {wg1 wg2 : WorkerGuards.Wg}
      (hExists : s.req.st ≠ 0)
      (hReb : (s.slot k).war.rebuilt = true ∧ (s.slot k).war.attempt = 1)
      (hNoHit : ¬receiptHit s k)
      (hSrAnsNone : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV ans, natV (s.slot k).expRev, boolV false, boolV true, natV s.req.prev]⟩ = none)
      (hSrSameNone : step SR rqP (ServerRequest.enc s.req)
        ⟨"answerSame", [boolV true, natV s.claim.gen, enumV ans, natV (s.slot k).expRev, boolV true, boolV true, natV s.req.prev]⟩ = none)
      (hRef : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"answerRefusalClassify", [boolV true, boolV false, enumV 0]⟩ = some (WorkerGuards.enc wg1))
      (hRefV : wg1.refusal = 1)
      (hCls : step WG wrP (WorkerGuards.enc wg1)
        ⟨"answerSendClassify", [boolV false, enumV 1, boolV true, enumV k.toNat, boolV true]⟩ = some (WorkerGuards.enc wg2))
      (hDropV : wg2.send = 3)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc (s.slot k).war) ⟨"settleDrop", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s (s.setSlot k ⟨wr', 0, .none, false⟩)
  | workerDropOnTerminalServerRefusal {s : JointState} (k : SlotKind) (ans refusalCls : Nat)
      {wr' : WorkerAnswerReplay.War} {wg1 wg2 : WorkerGuards.Wg}
      (hExists : s.req.st ≠ 0)
      (hFresh : (s.slot k).war.rebuilt = false ∧ (s.slot k).war.attempt = 1)
      (hNoHit : ¬receiptHit s k)
      (hSrAnsNone : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV ans, natV (s.slot k).expRev, boolV false, boolV true, natV s.req.prev]⟩ = none)
      (hSrSameNone : step SR rqP (ServerRequest.enc s.req)
        ⟨"answerSame", [boolV true, natV s.claim.gen, enumV ans, natV (s.slot k).expRev, boolV true, boolV true, natV s.req.prev]⟩ = none)
      (hCause : (refusalCls = 3 ∧ (s.req.st = 5 ∨ s.claim.st ≠ 2 ∨ s.claim.gen ≠ s.req.tgen)) ∨
        (refusalCls = 1 ∧ (s.req.st = 3 ∨ s.req.st = 4)))
      (hRef : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"answerRefusalClassify", [boolV true, boolV false, enumV (if refusalCls = 1 then 0 else 2)]⟩ = some (WorkerGuards.enc wg1))
      (hRefV : wg1.refusal = refusalCls)
      (hCls : step WG wrP (WorkerGuards.enc wg1)
        ⟨"answerSendClassify", [boolV false, enumV refusalCls, boolV (!(s.slot k).war.fbUsed), enumV k.toNat, boolV false]⟩ = some (WorkerGuards.enc wg2))
      (hDropV : wg2.send = 3)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc (s.slot k).war) ⟨"settleDrop", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s (s.setSlot k ⟨wr', 0, .none, false⟩)
  | workerClockAdvanceRetention {s : JointState} (k : SlotKind)
      (hOpen : (s.slot k).war.attempt = 1) :
      JointStep clP rqP wdP wrP s (s.setSlot k { s.slot k with retentionDue := true })
  | workerAbandonExpired {s : JointState} (k : SlotKind) {wr' : WorkerAnswerReplay.War}
      (hExists : s.req.st ≠ 0)
      (hDue : (s.slot k).war.attempt = 1 ∧ (s.slot k).retentionDue = true)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc (s.slot k).war) ⟨"settleDrop", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s (s.setSlot k ⟨wr', 0, .none, false⟩)
  | workerForgetOnClaimEnded {s : JointState} (k : SlotKind) {wr' : WorkerAnswerReplay.War}
      (hExists : s.req.st ≠ 0)
      (hEnded : s.claim.st ≠ 2 ∨ s.claim.gen ≠ s.req.tgen)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc (s.slot k).war) ⟨"settleDrop", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s (s.setSlot k ⟨wr', 0, .none, false⟩)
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
      (hWt : holderDoneRel wrP s.typedSlot.war wt')
      (hWr : holderDoneRel wrP s.resultSlot.war wr')
      (hWj : holderDoneRel wrP s.rejSlot.war wj') :
      JointStep clP rqP wdP wrP s { s with
        req := rq', deliv := wd',
        typedSlot := { s.typedSlot with war := wt' },
        resultSlot := { s.resultSlot with war := wr' },
        rejSlot := { s.rejSlot with war := wj' },
        noteKind := .holderNote }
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
      (hWt : holderDoneRel wrP s.typedSlot.war wt')
      (hWr : holderDoneRel wrP s.resultSlot.war wr')
      (hWj : holderDoneRel wrP s.rejSlot.war wj') :
      JointStep clP rqP wdP wrP s { s with
        claim := cl', req := rq', deliv := wd',
        typedSlot := { s.typedSlot with war := wt' },
        resultSlot := { s.resultSlot with war := wr' },
        rejSlot := { s.rejSlot with war := wj' },
        noteKind := .holderNote }

/-- Cross-kernel joint safety invariant across all 3 replay slots, server
receipts, and delivery revision tracking:
- Every open attempt (`attempt = 1`) carries `0 < expRev ≤ s.req.rev`;
- Every open rebuilt attempt OR any open attempt on a settled (`done`/`rejected`)
  request carries `0 < expRev < s.req.rev` (enabling the direct `ServerRequest`
  revision fence);
- Every terminal request (`3 ≤ s.req.st`) marks `resultSlot.war.srv = 3`
  (`holderFinal`) so fallback drops immediately without rewriting. -/
structure JointInv (clP rqP wdP wrP : Params) (s : JointState) : Prop where
  claimReach : Reachable SC clP (ServerClaim.enc s.claim)
  reqReach : Reachable SR rqP (ServerRequest.enc s.req)
  delivReach : Reachable WD wdP (WorkerDelivery.enc s.deliv)
  typedReach : Reachable WAR wrP (WorkerAnswerReplay.enc s.typedSlot.war)
  resultReach : Reachable WAR wrP (WorkerAnswerReplay.enc s.resultSlot.war)
  rejReach : Reachable WAR wrP (WorkerAnswerReplay.enc s.rejSlot.war)
  reqRevPos : s.req.st ≠ 0 → 1 ≤ s.req.rev
  lastDelivRevBound : s.lastDeliveredRev ≤ s.req.rev ∧
    (s.deliv.stage ≠ 0 → 0 < s.lastDeliveredRev) ∧
    ((s.req.st = 3 ∨ s.req.st = 4) → s.lastDeliveredRev < s.req.rev)
  absentClean : s.req.st = 0 →
    s.deliv.srv = 0 ∧ s.lastDeliveredRev = 0 ∧
    s.typedSlot.war.srv = 0 ∧ s.resultSlot.war.srv = 0 ∧ s.rejSlot.war.srv = 0 ∧
    s.noteKind = .none ∧ s.typedSlot.war.attempt = 0 ∧ s.resultSlot.war.attempt = 0 ∧ s.rejSlot.war.attempt = 0
  activeClaimMatchesTarget : (s.req.st = 1 ∨ s.req.st = 2) →
    s.claim.st = 2 ∧ s.claim.gen = s.req.tgen ∧
    s.deliv.srv ≠ 5 ∧ s.deliv.srv ≠ 6 ∧
    s.typedSlot.war.srv ≠ 3 ∧ s.resultSlot.war.srv ≠ 3 ∧ s.rejSlot.war.srv ≠ 3
  legacyCoupling : s.noteKind = .legacyReserved → s.deliv.srv = 2
  holderNoteFinal : s.noteKind = .holderNote →
    s.typedSlot.war.srv = 3 ∧ s.resultSlot.war.srv = 3 ∧ s.rejSlot.war.srv = 3
  terminalResultFinal : 3 ≤ s.req.st → s.resultSlot.war.srv = 3
  openExpRevBound : ∀ k : SlotKind,
    (s.slot k).war.attempt = 1 →
    0 < (s.slot k).expRev ∧ (s.slot k).expRev ≤ s.req.rev ∧
    (((s.slot k).war.rebuilt = true ∨ s.req.st = 3 ∨ s.req.st = 4) → (s.slot k).expRev < s.req.rev)
  nonResultNotFallbackWait : s.typedSlot.war.attempt ≠ 2 ∧ s.rejSlot.war.attempt ≠ 2
  rejReceiptMeansTerminal : s.rejReceipt.retained = true → 3 ≤ s.req.st

theorem init_joint_inv (clP rqP wdP wrP : Params) : JointInv clP rqP wdP wrP initJoint where
  claimReach := .init
  reqReach := .init
  delivReach := .init
  typedReach := .init
  resultReach := .init
  rejReach := .init
  reqRevPos := by simp [initJoint]
  lastDelivRevBound := by simp [initJoint]
  absentClean := fun _ => ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
  activeClaimMatchesTarget := by simp [initJoint]
  legacyCoupling := by simp [initJoint]
  holderNoteFinal := by simp [initJoint]
  terminalResultFinal := by simp [initJoint]
  openExpRevBound := fun k => by cases k <;> simp [JointState.slot, initJoint, initSlot, initWar]
  nonResultNotFallbackWait := by decide
  rejReceiptMeansTerminal := by simp [initJoint, emptyReceipt]

end KanderFormal.Proofs.WorkerRequestProgress
