import KanderFormal.Proofs.ServerClaim
import KanderFormal.Proofs.ServerRequest
import KanderFormal.Proofs.WorkerDelivery
import KanderFormal.Proofs.WorkerAnswerReplay
import KanderFormal.Proofs.WorkerGuards

/-!
Cross-workflow safety and progress proofs for ServerClaim × ServerRequest ×
WorkerDelivery × WorkerAnswerReplay × WorkerGuards
(`internal/server/requests.go`, `internal/worker/{deliver,ack,answer_replay}.go`).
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

/-- Joint state coupling `ServerClaim`, `ServerRequest`, `WorkerDelivery`,
`WorkerAnswerReplay`, and the server request note kind. -/
structure JointState where
  claim : ServerClaim.Cl
  req : ServerRequest.Rq
  deliv : WorkerDelivery.Wd
  replay : WorkerAnswerReplay.War
  noteKind : ReqNoteKind

def initJoint : JointState where
  claim := ⟨false, 0, 0, false⟩
  req := ⟨0, 0, 0, false, 0⟩
  deliv := ⟨0, false, 0, 0⟩
  replay := ⟨0, 0, false, false, false, false, 0⟩
  noteKind := .none

private def wgZero : WorkerGuards.Wg := ⟨0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0⟩

/-- Atomic cross-component transition relation directly stepping `ServerClaim`,
`ServerRequest`, `WorkerDelivery`, `WorkerAnswerReplay`, and `WorkerGuards`. -/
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
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"submit", [enumV 0]⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with replay := wr' }
  | workerSendTypedOk {s : JointState} {rq' : ServerRequest.Rq} {wd' : WorkerDelivery.Wd}
      {wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hFresh : s.replay.rebuilt = false ∧ s.replay.openKind = 0)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"answerSendClassify", [boolV true, enumV 0, boolV true, enumV 0, boolV false]⟩ = some (WorkerGuards.enc wg1))
      (hClsV : wg1.send = 0)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV s.req.rev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"recordTyped", []⟩ = some (WorkerDelivery.enc wd'))
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with req := rq', deliv := wd', replay := wr', noteKind := .typed }
  | workerSubmitAck {s : JointState} {wr' : WorkerAnswerReplay.War}
      (hExists : s.req.st ≠ 0)
      (hPr : s.deliv.stage = 3)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"submit", [enumV 1]⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with replay := wr' }
  | workerSendAckOk {s : JointState} {rq' : ServerRequest.Rq} {wd' : WorkerDelivery.Wd}
      {wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hFresh : s.replay.rebuilt = false ∧ s.replay.openKind = 1)
      (hCls : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"answerSendClassify", [boolV true, enumV 0, boolV true, enumV 1, boolV false]⟩ = some (WorkerGuards.enc wg1))
      (hClsV : wg1.send = 0)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV s.req.rev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"recordAck", []⟩ = some (WorkerDelivery.enc wd'))
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with req := rq', deliv := wd', replay := wr', noteKind := .acked }
  | workerAckRevConflictFallback {s : JointState} {wr' : WorkerAnswerReplay.War} {wg1 wg2 : WorkerGuards.Wg}
      (hExists : s.req.st ≠ 0)
      (hRef : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"answerRefusalClassify", [boolV true, boolV false, enumV 0]⟩ = some (WorkerGuards.enc wg1))
      (hRefV : wg1.refusal = 1)
      (hCls : step WG wrP (WorkerGuards.enc wg1)
        ⟨"answerSendClassify", [boolV false, enumV 1, boolV true, enumV 1, boolV false]⟩ = some (WorkerGuards.enc wg2))
      (hClsV : wg2.send = 1)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"sendRevConflict", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with replay := wr' }
  | workerFallbackResolve {s : JointState} {wr' : WorkerAnswerReplay.War}
      (hExists : s.req.st ≠ 0)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"fallbackResolve", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with replay := wr' }
  | workerSubmitRejection {s : JointState} {wr' : WorkerAnswerReplay.War} {wg1 : WorkerGuards.Wg}
      (hProp : s.req.prop = true ∧ (s.req.st = 1 ∨ s.req.st = 2))
      (hUsab : step WG wrP (WorkerGuards.enc wgZero)
        ⟨"proposalUsability", [boolV true, boolV false, boolV true, boolV true]⟩ = some (WorkerGuards.enc wg1))
      (hUsabV : wg1.proposal = 2)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"submit", [enumV 2]⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with replay := wr' }
  | workerSendRejectionOk {s : JointState} {rq' : ServerRequest.Rq} {wd' : WorkerDelivery.Wd}
      {wr' : WorkerAnswerReplay.War}
      (hFresh : s.replay.rebuilt = false ∧ s.replay.openKind = 2)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 4, natV s.req.rev, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"rejectProposal", []⟩ = some (WorkerDelivery.enc wd') ∨
        step WD wdP (WorkerDelivery.enc s.deliv) ⟨"recheckReject", []⟩ = some (WorkerDelivery.enc wd'))
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with req := rq', deliv := wd', replay := wr', noteKind := .rejected }
  | workerSettleDrop {s : JointState} {wr' : WorkerAnswerReplay.War}
      (hExists : s.req.st ≠ 0)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"settleDrop", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with replay := wr' }
  | workerRestart {s : JointState} {wd' : WorkerDelivery.Wd} {wr' : WorkerAnswerReplay.War}
      (hWd : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"workerRestart", []⟩ = some (WorkerDelivery.enc wd'))
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"workerRestart", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with deliv := wd', replay := wr' }
  | workerRebuild {s : JointState} {wr' : WorkerAnswerReplay.War}
      (hExists : s.req.st ≠ 0)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"rebuild", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with replay := wr' }
  | workerSendRebuiltReceipt {s : JointState} {wr' : WorkerAnswerReplay.War}
      (hExists : s.req.st ≠ 0)
      (hReb : s.replay.rebuilt = true)
      (hWr : step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc wr')) :
      JointStep clP rqP wdP wrP s { s with replay := wr' }
  | holderAnswerTerminal {s : JointState} {rq' : ServerRequest.Rq} {wd' : WorkerDelivery.Wd}
      {wr' : WorkerAnswerReplay.War} (ans : Nat)
      (hAns : ans = 3 ∨ ans = 4)
      (hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc s.claim))
      (hRq : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV ans, natV 0, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq'))
      (hWd : if s.deliv.srv ≠ 5 ∧ s.deliv.srv ≠ 6 then
          step WD wdP (WorkerDelivery.enc s.deliv) ⟨"holderFinish", []⟩ = some (WorkerDelivery.enc wd')
        else wd' = s.deliv)
      (hWr : if s.replay.srv ≠ 3 then
          step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"holderDone", []⟩ = some (WorkerAnswerReplay.enc wr')
        else wr' = s.replay) :
      JointStep clP rqP wdP wrP s { s with req := rq', deliv := wd', replay := wr', noteKind := .holderNote }
  | leaseExpire {s : JointState} {cl' : ServerClaim.Cl}
      (hCl : step SC clP (ServerClaim.enc s.claim) ⟨"expire", []⟩ = some (ServerClaim.enc cl')) :
      JointStep clP rqP wdP wrP s { s with claim := cl' }
  | handoffSupersede {s : JointState} {cl' : ServerClaim.Cl} {rq' : ServerRequest.Rq}
      {wd' : WorkerDelivery.Wd} {wr' : WorkerAnswerReplay.War}
      (hCl : step SC clP (ServerClaim.enc s.claim)
        ⟨"takeover", [natV s.claim.gen, boolV true, boolV false, natV 0, natV 0]⟩ = some (ServerClaim.enc cl'))
      (hRq : step SR rqP (ServerRequest.enc s.req) ⟨"supersede", [natV cl'.gen]⟩ = some (ServerRequest.enc rq'))
      (hWd : if s.deliv.srv ≠ 5 ∧ s.deliv.srv ≠ 6 then
          step WD wdP (WorkerDelivery.enc s.deliv) ⟨"holderFinish", []⟩ = some (WorkerDelivery.enc wd')
        else wd' = s.deliv)
      (hWr : if s.replay.srv ≠ 3 then
          step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"holderDone", []⟩ = some (WorkerAnswerReplay.enc wr')
        else wr' = s.replay) :
      JointStep clP rqP wdP wrP s { s with claim := cl', req := rq', deliv := wd', replay := wr', noteKind := .holderNote }

/-- Cross-kernel joint safety invariant. -/
structure JointInv (clP rqP wdP wrP : Params) (s : JointState) : Prop where
  claimReach : Reachable SC clP (ServerClaim.enc s.claim)
  reqReach : Reachable SR rqP (ServerRequest.enc s.req)
  delivReach : Reachable WD wdP (WorkerDelivery.enc s.deliv)
  replayReach : Reachable WAR wrP (WorkerAnswerReplay.enc s.replay)
  absentClean : s.req.st = 0 → s.deliv.srv = 0 ∧ s.replay.srv = 0 ∧ s.noteKind = .none
  activeClaimMatchesTarget : (s.req.st = 1 ∨ s.req.st = 2) →
    s.claim.st = 2 ∧ s.claim.gen = s.req.tgen ∧ s.deliv.srv ≠ 5 ∧ s.deliv.srv ≠ 6 ∧ s.replay.srv ≠ 3
  legacyCoupling : s.noteKind = .legacyReserved → s.deliv.srv = 2
  terminalNotActiveNote : (s.req.st = 3 ∨ s.req.st = 4 ∨ s.req.st = 5) → s.replay.srv ≠ 0

theorem init_joint_inv (clP rqP wdP wrP : Params) : JointInv clP rqP wdP wrP initJoint where
  claimReach := .init
  reqReach := .init
  delivReach := .init
  replayReach := .init
  absentClean := fun _ => ⟨rfl, rfl, rfl⟩
  activeClaimMatchesTarget := by simp [initJoint]
  legacyCoupling := by simp [initJoint]
  terminalNotActiveNote := by simp [initJoint]

private theorem ite_some_cl {c : Prop} [Decidable c] {z cl' : ServerClaim.Cl}
    (h : (if c then some (ServerClaim.enc z) else none) = some (ServerClaim.enc cl')) : c ∧ cl' = z := by
  split at h
  · exact ⟨‹_›, (ServerClaim.enc_inj (Option.some.inj h)).symm⟩
  · cases h

private theorem ite_some_rq {c : Prop} [Decidable c] {z rq' : ServerRequest.Rq}
    (h : (if c then some (ServerRequest.enc z) else none) = some (ServerRequest.enc rq')) : c ∧ rq' = z := by
  split at h
  · exact ⟨‹_›, (ServerRequest.enc_inj (Option.some.inj h)).symm⟩
  · cases h

private theorem ite_some_wd {c : Prop} [Decidable c] {z wd' : WorkerDelivery.Wd}
    (h : (if c then some (WorkerDelivery.enc z) else none) = some (WorkerDelivery.enc wd')) : c ∧ wd' = z := by
  split at h
  · exact ⟨‹_›, (WorkerDelivery.enc_inj (Option.some.inj h)).symm⟩
  · cases h

private theorem ite_some_war {c : Prop} [Decidable c] {z wr' : WorkerAnswerReplay.War}
    (h : (if c then some (WorkerAnswerReplay.enc z) else none) = some (WorkerAnswerReplay.enc wr')) : c ∧ wr' = z := by
  split at h
  · exact ⟨‹_›, (WorkerAnswerReplay.enc_inj (Option.some.inj h)).symm⟩
  · cases h

theorem jointStep_preserves_inv {clP rqP wdP wrP : Params} {s s' : JointState}
    (hi : JointInv clP rqP wdP wrP s) (hs : JointStep clP rqP wdP wrP s s') :
    JointInv clP rqP wdP wrP s' := by
  have hWarSrvLt : s.replay.srv < 4 := by
    obtain ⟨_, heq, -, -, hlt⟩ := WorkerAnswerReplay.shape (WorkerAnswerReplay.reachable_inv hi.replayReach).1
    obtain rfl := WorkerAnswerReplay.enc_inj heq
    exact hlt
  cases hs with
  | claimTask hNoReq hCl =>
    exact ⟨.step _ hi.claimReach hCl, hi.reqReach, hi.delivReach, hi.replayReach,
      hi.absentClean, by simp [hNoReq], hi.legacyCoupling, by simp [hNoReq]⟩
  | createRequest prop inRev hStand hRq =>
    have hRqRaw := hRq
    rw [ServerClaim.step_standing] at hStand
    obtain ⟨⟨_, hSt2, _⟩, _⟩ := ite_some_cl hStand
    rw [ServerRequest.step_create] at hRq
    obtain ⟨⟨_, _, _, hSt0, _, _, _⟩, rfl⟩ := ite_some_rq hRq
    obtain ⟨hd0, hr0, _⟩ := hi.absentClean hSt0
    exact ⟨hi.claimReach, .step _ hi.reqReach hRqRaw, hi.delivReach, hi.replayReach,
      by simp, fun _ => ⟨hSt2, rfl, by simp [hd0], by simp [hd0], by simp [hr0]⟩, by simp, by simp⟩
  | seedLegacyReservation hW hRq hWd _ _ =>
    have hRqRaw := hRq; have hWdRaw := hWd
    rw [ServerClaim.step_write] at hW
    obtain ⟨⟨_, _, hH⟩, _⟩ := ite_some_cl hW
    rw [ServerRequest.step_answer] at hRq
    obtain ⟨⟨_, _, _, _, _, hAC, _, hNS⟩, rfl⟩ := ite_some_rq hRq
    rw [WorkerDelivery.step_seedLegacy] at hWd
    obtain ⟨_, rfl⟩ := ite_some_wd hWd
    have hSt12 : s.req.st = 1 ∨ s.req.st = 2 := by
      have ⟨_, _, hne0, _, hne5, _, _⟩ := hAC
      obtain ⟨_, hq, hlt, _, _, _⟩ := ServerRequest.shape (reachable_conforms ServerRequest.wellTyped hi.reqReach)
      obtain rfl := ServerRequest.enc_inj hq; omega
    have ⟨hcl2, hclg, _, _, hwr3⟩ := hi.activeClaimMatchesTarget hSt12
    exact ⟨hi.claimReach, .step _ hi.reqReach hRqRaw, .step _ hi.delivReach hWdRaw, hi.replayReach,
      by simp, fun _ => ⟨hcl2, hclg, by simp, by simp, hwr3⟩, fun _ => rfl, by simp⟩
  | workerReserve _ _ hW hRq hWd =>
    have hRqRaw := hRq; have hWdRaw := hWd
    rw [ServerRequest.step_answer] at hRq
    obtain ⟨⟨_, _, _, _, _, hAC, _, hNS⟩, rfl⟩ := ite_some_rq hRq
    rw [WorkerDelivery.step_reserve] at hWd
    obtain ⟨_, rfl⟩ := ite_some_wd hWd
    have hSt12 : s.req.st = 1 ∨ s.req.st = 2 := by
      have ⟨_, _, hne0, _, hne5, _, _⟩ := hAC
      obtain ⟨_, hq, hlt, _, _, _⟩ := ServerRequest.shape (reachable_conforms ServerRequest.wellTyped hi.reqReach)
      obtain rfl := ServerRequest.enc_inj hq; omega
    have ⟨hcl2, hclg, _, _, hwr3⟩ := hi.activeClaimMatchesTarget hSt12
    exact ⟨hi.claimReach, .step _ hi.reqReach hRqRaw, .step _ hi.delivReach hWdRaw, hi.replayReach,
      by simp, fun _ => ⟨hcl2, hclg, by simp, by simp, hwr3⟩, by simp, by simp⟩
  | workerResume _ _ _ _ _ hWd =>
    have hWdRaw := hWd
    rw [WorkerDelivery.step_resume] at hWd
    obtain ⟨_, rfl⟩ := ite_some_wd hWd
    exact ⟨hi.claimReach, hi.reqReach, .step _ hi.delivReach hWdRaw, hi.replayReach,
      hi.absentClean, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.terminalNotActiveNote⟩
  | workerAbortBeforeMark hEx hWd =>
    have hWdRaw := hWd
    rw [WorkerDelivery.step_abortBeforeMark] at hWd
    obtain ⟨_, rfl⟩ := ite_some_wd hWd
    exact ⟨hi.claimReach, hi.reqReach, .step _ hi.delivReach hWdRaw, hi.replayReach,
      fun h0 => absurd h0 hEx, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.terminalNotActiveNote⟩
  | workerMarkDelivered hEx hWd =>
    have hWdRaw := hWd
    rw [WorkerDelivery.step_markDelivered] at hWd
    obtain ⟨_, rfl⟩ := ite_some_wd hWd
    exact ⟨hi.claimReach, hi.reqReach, .step _ hi.delivReach hWdRaw, hi.replayReach,
      fun h0 => absurd h0 hEx, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.terminalNotActiveNote⟩
  | workerTypePrompt ok hEx hWd =>
    have hWdRaw := hWd
    rw [WorkerDelivery.step_typePrompt] at hWd
    obtain ⟨_, rfl⟩ := ite_some_wd hWd
    exact ⟨hi.claimReach, hi.reqReach, .step _ hi.delivReach hWdRaw, hi.replayReach,
      fun h0 => absurd h0 hEx, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.terminalNotActiveNote⟩
  | workerSubmitTyped hEx _ hWr =>
    have hWrRaw := hWr
    rw [WorkerAnswerReplay.step_submit wrP s.replay 0 (by decide)] at hWr
    obtain ⟨_, rfl⟩ := ite_some_war hWr
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, .step _ hi.replayReach hWrRaw,
      fun h0 => absurd h0 hEx, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.terminalNotActiveNote⟩
  | workerSendTypedOk hFresh _ _ _ hRq hWd hWr =>
    have hRqRaw := hRq; have hWdRaw := hWd; have hWrRaw := hWr
    rw [ServerRequest.step_answer] at hRq
    obtain ⟨⟨_, _, _, _, _, hAC, _, hNS⟩, rfl⟩ := ite_some_rq hRq
    rw [WorkerDelivery.step_recordTyped] at hWd
    obtain ⟨_, rfl⟩ := ite_some_wd hWd
    rw [WorkerAnswerReplay.step_sendOk wrP s.replay hWarSrvLt] at hWr
    obtain ⟨_, rfl⟩ := ite_some_war hWr
    have hSt12 : s.req.st = 1 ∨ s.req.st = 2 := by
      have ⟨_, _, hne0, _, hne5, _, _⟩ := hAC
      obtain ⟨_, hq, hlt, _, _, _⟩ := ServerRequest.shape (reachable_conforms ServerRequest.wellTyped hi.reqReach)
      obtain rfl := ServerRequest.enc_inj hq; omega
    have ⟨hcl2, hclg, _, _, hwr3⟩ := hi.activeClaimMatchesTarget hSt12
    exact ⟨hi.claimReach, .step _ hi.reqReach hRqRaw, .step _ hi.delivReach hWdRaw,
      .step _ hi.replayReach hWrRaw, by simp,
      fun _ => ⟨hcl2, hclg, by simp, by simp, by simp [hFresh.1, hFresh.2, hwr3]⟩, by simp, by simp⟩
  | workerSubmitAck hEx _ hWr =>
    have hWrRaw := hWr
    rw [WorkerAnswerReplay.step_submit wrP s.replay 1 (by decide)] at hWr
    obtain ⟨_, rfl⟩ := ite_some_war hWr
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, .step _ hi.replayReach hWrRaw,
      fun h0 => absurd h0 hEx, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.terminalNotActiveNote⟩
  | workerSendAckOk hFresh _ _ _ hRq hWd hWr =>
    have hRqRaw := hRq; have hWdRaw := hWd; have hWrRaw := hWr
    rw [ServerRequest.step_answer] at hRq
    obtain ⟨⟨_, _, _, _, _, hAC, _, hNS⟩, rfl⟩ := ite_some_rq hRq
    rw [WorkerDelivery.step_recordAck] at hWd
    obtain ⟨_, rfl⟩ := ite_some_wd hWd
    rw [WorkerAnswerReplay.step_sendOk wrP s.replay hWarSrvLt] at hWr
    obtain ⟨_, rfl⟩ := ite_some_war hWr
    have hSt12 : s.req.st = 1 ∨ s.req.st = 2 := by
      have ⟨_, _, hne0, _, hne5, _, _⟩ := hAC
      obtain ⟨_, hq, hlt, _, _, _⟩ := ServerRequest.shape (reachable_conforms ServerRequest.wellTyped hi.reqReach)
      obtain rfl := ServerRequest.enc_inj hq; omega
    have ⟨hcl2, hclg, _, _, _⟩ := hi.activeClaimMatchesTarget hSt12
    exact ⟨hi.claimReach, .step _ hi.reqReach hRqRaw, .step _ hi.delivReach hWdRaw,
      .step _ hi.replayReach hWrRaw, by simp,
      fun _ => ⟨hcl2, hclg, by simp, by simp, by simp [hFresh.1, hFresh.2]⟩, by simp, by simp⟩
  | workerAckRevConflictFallback hEx _ _ _ _ hWr =>
    have hWrRaw := hWr
    rw [WorkerAnswerReplay.step_sendRevConflict] at hWr
    obtain ⟨_, rfl⟩ := ite_some_war hWr
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, .step _ hi.replayReach hWrRaw,
      fun h0 => absurd h0 hEx, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.terminalNotActiveNote⟩
  | workerFallbackResolve hEx hWr =>
    have hWrRaw := hWr
    rw [WorkerAnswerReplay.step_fallbackResolve] at hWr
    obtain ⟨_, rfl⟩ := ite_some_war hWr
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, .step _ hi.replayReach hWrRaw,
      fun h0 => absurd h0 hEx, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.terminalNotActiveNote⟩
  | workerSubmitRejection hProp _ _ hWr =>
    have hWrRaw := hWr
    rw [WorkerAnswerReplay.step_submit wrP s.replay 2 (by decide)] at hWr
    obtain ⟨_, rfl⟩ := ite_some_war hWr
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, .step _ hi.replayReach hWrRaw,
      fun h0 => by simp only at h0; rcases hProp.2 with h | h <;> omega,
      hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.terminalNotActiveNote⟩
  | workerSendRejectionOk hFresh _ hRq hWd hWr =>
    have hRqRaw := hRq; have hWrRaw := hWr
    rw [ServerRequest.step_answer] at hRq
    obtain ⟨_, rfl⟩ := ite_some_rq hRq
    rw [WorkerAnswerReplay.step_sendOk wrP s.replay hWarSrvLt] at hWr
    obtain ⟨_, rfl⟩ := ite_some_war hWr
    refine ⟨hi.claimReach, .step _ hi.reqReach hRqRaw, ?_, .step _ hi.replayReach hWrRaw,
      by simp, by simp, by simp, fun _ => by simp [hFresh.1, hFresh.2]⟩
    rcases hWd with h | h <;> exact .step _ hi.delivReach h
  | workerSettleDrop hEx hWr =>
    have hWrRaw := hWr
    rw [WorkerAnswerReplay.step_settleDrop] at hWr
    obtain ⟨_, rfl⟩ := ite_some_war hWr
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, .step _ hi.replayReach hWrRaw,
      fun h0 => absurd h0 hEx, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.terminalNotActiveNote⟩
  | workerRestart hWd hWr =>
    have hWdRaw := hWd; have hWrRaw := hWr
    rw [WorkerDelivery.step_workerRestart] at hWd
    obtain rfl := WorkerDelivery.enc_inj (Option.some.inj hWd)
    rw [WorkerAnswerReplay.step_workerRestart] at hWr
    obtain rfl := WorkerAnswerReplay.enc_inj (Option.some.inj hWr)
    exact ⟨hi.claimReach, hi.reqReach, .step _ hi.delivReach hWdRaw, .step _ hi.replayReach hWrRaw,
      hi.absentClean, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.terminalNotActiveNote⟩
  | workerRebuild hEx hWr =>
    have hWrRaw := hWr
    rw [WorkerAnswerReplay.step_rebuild] at hWr
    obtain ⟨_, rfl⟩ := ite_some_war hWr
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, .step _ hi.replayReach hWrRaw,
      fun h0 => absurd h0 hEx, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.terminalNotActiveNote⟩
  | workerSendRebuiltReceipt hEx hReb hWr =>
    have hWrRaw := hWr
    rw [WorkerAnswerReplay.step_sendOk wrP s.replay hWarSrvLt] at hWr
    obtain ⟨_, rfl⟩ := ite_some_war hWr
    have hsEq : (if s.replay.rebuilt = true then s.replay.srv else
        if s.replay.openKind = 1 then 1 else if s.replay.openKind = 2 then 2 else s.replay.srv) = s.replay.srv := by
      simp [hReb]
    exact ⟨hi.claimReach, hi.reqReach, hi.delivReach, .step _ hi.replayReach hWrRaw,
      fun h0 => absurd h0 hEx,
      fun h12 => by simpa [hsEq] using hi.activeClaimMatchesTarget h12,
      hi.legacyCoupling,
      fun ht => by simpa [hsEq] using hi.terminalNotActiveNote ht⟩
  | holderAnswerTerminal ans hAns _ hRq hWd hWr =>
    have hRqRaw := hRq
    rw [ServerRequest.step_answer] at hRq
    obtain ⟨_, rfl⟩ := ite_some_rq hRq
    split at hWr
    · have hWrRaw := hWr
      rw [WorkerAnswerReplay.step_holderDone] at hWr
      obtain ⟨_, rfl⟩ := ite_some_war hWr
      refine ⟨hi.claimReach, .step _ hi.reqReach hRqRaw, ?_, .step _ hi.replayReach hWrRaw,
        by rcases hAns with rfl | rfl <;> simp, by rcases hAns with rfl | rfl <;> simp, by simp, by simp⟩
      split at hWd
      · exact .step _ hi.delivReach hWd
      · subst hWd; exact hi.delivReach
    · rename_i hn
      have h3 : s.replay.srv = 3 := Classical.byContradiction hn
      subst hWr
      refine ⟨hi.claimReach, .step _ hi.reqReach hRqRaw, ?_, hi.replayReach,
        by rcases hAns with rfl | rfl <;> simp, by rcases hAns with rfl | rfl <;> simp, by simp, by simp [h3]⟩
      split at hWd
      · exact .step _ hi.delivReach hWd
      · subst hWd; exact hi.delivReach
  | leaseExpire hCl =>
    have hClRaw := hCl
    rw [ServerClaim.step_expire] at hCl
    obtain ⟨_, rfl⟩ := ite_some_cl hCl
    exact ⟨.step _ hi.claimReach hClRaw, hi.reqReach, hi.delivReach, hi.replayReach,
      hi.absentClean, hi.activeClaimMatchesTarget, hi.legacyCoupling, hi.terminalNotActiveNote⟩
  | handoffSupersede hCl hRq hWd hWr =>
    have hClRaw := hCl; have hRqRaw := hRq
    rw [ServerClaim.step_takeover] at hCl
    obtain ⟨_, rfl⟩ := ite_some_cl hCl
    rw [ServerRequest.step_supersede] at hRq
    obtain ⟨_, rfl⟩ := ite_some_rq hRq
    split at hWr
    · have hWrRaw := hWr
      rw [WorkerAnswerReplay.step_holderDone] at hWr
      obtain ⟨_, rfl⟩ := ite_some_war hWr
      refine ⟨.step _ hi.claimReach hClRaw, .step _ hi.reqReach hRqRaw, ?_, .step _ hi.replayReach hWrRaw,
        by simp, by simp, by simp, by simp⟩
      split at hWd
      · exact .step _ hi.delivReach hWd
      · subst hWd; exact hi.delivReach
    · rename_i hn
      have h3 : s.replay.srv = 3 := Classical.byContradiction hn
      subst hWr
      refine ⟨.step _ hi.claimReach hClRaw, .step _ hi.reqReach hRqRaw, ?_, hi.replayReach,
        by simp, by simp, by simp, by simp [h3]⟩
      split at hWd
      · exact .step _ hi.delivReach hWd
      · subst hWd; exact hi.delivReach

theorem joint_invariant_from {clP rqP wdP wrP : Params} {a b : JointState}
    (ha : JointInv clP rqP wdP wrP a) (hp : Path (JointStep clP rqP wdP wrP) a b) :
    JointInv clP rqP wdP wrP b := by
  induction hp with
  | nil _ => exact ha
  | cons h _ ih => exact ih (jointStep_preserves_inv ha h)

theorem joint_invariant {clP rqP wdP wrP : Params} {s : JointState}
    (hr : Path (JointStep clP rqP wdP wrP) initJoint s) : JointInv clP rqP wdP wrP s :=
  joint_invariant_from (init_joint_inv clP rqP wdP wrP) hr

/-! ## Core cross-workflow safety and progress theorems -/

/-- Theorem 1: At-most-once typing across arbitrary crashes and restarts, and
typing always follows disk-persisted `delivered = true`. -/
theorem at_most_once_typing {clP rqP wdP wrP : Params} {s : JointState}
    (hr : Path (JointStep clP rqP wdP wrP) initJoint s) :
    s.deliv.typedCount ≤ 1 ∧ (s.deliv.typedCount = 1 → s.deliv.delivered = true) :=
  ⟨WorkerDelivery.typed_le_one (joint_invariant hr).delivReach,
    WorkerDelivery.typed_implies_delivered (joint_invariant hr).delivReach⟩

private theorem post_mark_restart_step_locked {clP rqP wdP wrP : Params} {a b : JointState}
    (hd : a.deliv.delivered = true) (hi : a.deliv.stage = 0)
    (hs : JointStep clP rqP wdP wrP a b) :
    b.deliv.delivered = true ∧ b.deliv.stage = 0 ∧ b.deliv.typedCount = a.deliv.typedCount := by
  cases hs with
  | seedLegacyReservation _ _ hWd _ _ | workerReserve _ _ _ _ hWd | workerResume _ _ _ _ _ hWd
    | workerAbortBeforeMark _ hWd | workerMarkDelivered _ hWd | workerTypePrompt _ _ hWd
    | workerSendTypedOk _ _ _ _ _ hWd _ | workerSendAckOk _ _ _ _ _ hWd _ | workerRestart hWd _ =>
    exact WorkerDelivery.post_mark_restart_never_retypes hd hi hWd
  | workerSendRejectionOk _ _ _ hWd _ =>
    rcases hWd with h | h <;> exact WorkerDelivery.post_mark_restart_never_retypes hd hi h
  | holderAnswerTerminal _ _ _ _ hWd _ | handoffSupersede _ _ hWd _ =>
    split at hWd
    · exact WorkerDelivery.post_mark_restart_never_retypes hd hi hWd
    · subst hWd; exact ⟨hd, hi, rfl⟩
  | _ => exact ⟨hd, hi, rfl⟩

/-- Theorem 2: Once `markDelivered` persisted `delivered = true` and the worker
restarts (`stage = 0`), NO subsequent finite sequence of steps can ever invoke
`typePrompt` again (`typedCount` stays frozen forever). -/
theorem crash_after_mark_never_retypes {clP rqP wdP wrP : Params} {s s' : JointState}
    (hd : s.deliv.delivered = true) (hRestart : s.deliv.stage = 0)
    (hp : Path (JointStep clP rqP wdP wrP) s s') :
    s'.deliv.delivered = true ∧ s'.deliv.stage = 0 ∧ s'.deliv.typedCount = s.deliv.typedCount := by
  induction hp with
  | nil _ => exact ⟨hd, hRestart, rfl⟩
  | cons h _ ih =>
    obtain ⟨hd1, hs1, ht1⟩ := post_mark_restart_step_locked hd hRestart h
    obtain ⟨hd2, hs2, ht2⟩ := ih hd1 hs1
    exact ⟨hd2, hs2, ht2.trans ht1⟩

/-- Theorem 3: If the worker crashes BEFORE `markDelivered` (`noteKind = .reserved`,
`deliv.srv = 1`, `deliv.delivered = false`, `req.st = 2`, active holder claim),
restarting safely resumes via `reservedUntyped`, marks delivered, and types once. -/
theorem crash_before_mark_safely_resumes {clP rqP wdP wrP : Params} {s : JointState}
    (hr : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hNote : s.noteKind = .reserved)
    (hReq : s.req.st = 2)
    (hDeliv : s.deliv.srv = 1 ∧ s.deliv.delivered = false ∧ s.deliv.typedCount = 0)
    (hMax : 0 < wdP "maxTyped") :
    ∃ s', Path (JointStep clP rqP wdP wrP) s s' ∧
      s'.deliv.delivered = true ∧ s'.deliv.typedCount = 1 ∧ s'.deliv.stage = 3 := by
  have hi := joint_invariant hr
  obtain ⟨hcl2, hclg, _, _, _⟩ := hi.activeClaimMatchesTarget (.inr hReq)
  obtain ⟨cz, hcz, _, hcgenle⟩ := ServerClaim.shape (ServerClaim.reachable_inv hi.claimReach).1
  obtain rfl := ServerClaim.enc_inj hcz
  obtain ⟨rz, hrz, _, hrevle, htgenle, hprevle⟩ := ServerRequest.shape (reachable_conforms ServerRequest.wellTyped hi.reqReach)
  obtain rfl := ServerRequest.enc_inj hrz
  -- Step 1: workerRestart
  let s1 : JointState := { s with
    deliv := { s.deliv with stage := 0 },
    replay := { s.replay with attempt := 0, rebuilt := false, fbUsed := false, closedRej := false, tableRebuilt := false } }
  have hs1 : JointStep clP rqP wdP wrP s s1 :=
    .workerRestart (WorkerDelivery.step_workerRestart wdP s.deliv) (WorkerAnswerReplay.step_workerRestart wrP s.replay)
  -- Step 2: workerResume
  have hCand := WorkerGuards.candidateFilter_spec wrP wgZero 1 (by decide) true true false
  have hW : step SC clP (ServerClaim.enc s1.claim) ⟨"write", [natV s1.claim.gen, natV s1.claim.gen, boolV false]⟩ =
      some (ServerClaim.enc s1.claim) := by
    rw [ServerClaim.step_write]; simp [hcgenle, ServerClaim.Holder, hcl2, s1]
  have hRqSame : step SR rqP (ServerRequest.enc s1.req)
      ⟨"answerSame", [boolV true, natV s1.claim.gen, enumV 2, natV s1.req.rev, boolV true, boolV true, natV s1.req.prev]⟩ =
      some (ServerRequest.enc s1.req) := by
    rw [ServerRequest.step_answerSame]
    simp [s1, hclg, htgenle, hrevle, hprevle, ServerRequest.AnsChecks, ServerRequest.SameAns, hReq]
  let s2 : JointState := { s1 with deliv := { s1.deliv with stage := 1 } }
  have hs2 : JointStep clP rqP wdP wrP s1 s2 :=
    .workerResume hNote (by simpa [s1, hDeliv.2.1] using hCand) rfl hW hRqSame
      (by rw [WorkerDelivery.step_resume]; simp [s1, hDeliv.1, hDeliv.2.1])
  -- Step 3: workerMarkDelivered
  let s3 : JointState := { s2 with deliv := { s2.deliv with delivered := true, stage := 2 } }
  have hs3 : JointStep clP rqP wdP wrP s2 s3 :=
    .workerMarkDelivered (by simp [s2, s1, hReq]) (by rw [WorkerDelivery.step_markDelivered]; simp [s2, s1, hDeliv.1, hDeliv.2.1])
  -- Step 4: workerTypePrompt true
  let s4 : JointState := { s3 with deliv := { s3.deliv with typedCount := s3.deliv.typedCount + 1, stage := 3 } }
  have hs4 : JointStep clP rqP wdP wrP s3 s4 :=
    .workerTypePrompt true (by simp [s3, s2, s1, hReq])
      (by rw [WorkerDelivery.step_typePrompt]; simp [s3, s2, s1, hDeliv.2.2, hMax])
  exact ⟨s4, .cons hs1 (.cons hs2 (.cons hs3 (.cons hs4 (.nil _)))), rfl, by simp [s4, s3, s2, s1, hDeliv.2.2], rfl⟩

/-- Theorem 4: Legacy reservations are never resumed or typed (`typedCount = 0`). -/
theorem legacy_reservation_never_typed {clP rqP wdP wrP : Params} {s : JointState}
    (hr : Path (JointStep clP rqP wdP wrP) initJoint s) (hLeg : s.noteKind = .legacyReserved) :
    s.deliv.typedCount = 0 ∧
    step WD wdP (WorkerDelivery.enc s.deliv) ⟨"resume", []⟩ = none ∧
    (∀ ok, step WD wdP (WorkerDelivery.enc s.deliv) ⟨"typePrompt", [boolV ok]⟩ = none) := by
  have hi := joint_invariant hr
  obtain ⟨ht0, hRes, _, hTyp⟩ := WorkerDelivery.legacy_never_resumed_or_typed hi.delivReach (hi.legacyCoupling hLeg)
  exact ⟨ht0, hRes, hTyp⟩

/-- Theorem 5: When `s.replay.rebuilt = true`, fallback (`sendRevConflict`) is
refused, every non-holder `WorkerAnswerReplay` step preserves `replay.srv`,
every `workerSendRebuiltReceipt` step leaves `s.req` and `s.noteKind` unchanged,
and fresh worker answer mutations (`rebuilt = false`) cannot fire. -/
theorem rebuild_never_mutates_server_request {clP rqP wdP wrP : Params} {s : JointState}
    (hr : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hReb : s.replay.rebuilt = true) :
    step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"sendRevConflict", []⟩ = none ∧
    (∀ {wr' e}, e ≠ ⟨"holderDone", []⟩ →
      step WAR wrP (WorkerAnswerReplay.enc s.replay) e = some (WorkerAnswerReplay.enc wr') →
      wr'.srv = s.replay.srv) ∧
    (∀ {wr'}, step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc wr') →
      ({ s with replay := wr' } : JointState).req = s.req ∧
      ({ s with replay := wr' } : JointState).noteKind = s.noteKind) := by
  have hi := joint_invariant hr
  exact ⟨WorkerAnswerReplay.neg_rebuilt_fallback_refused wrP s.replay hReb,
    fun hne hstep => (WorkerAnswerReplay.rebuilt_never_mutates_srv hi.replayReach hReb hne hstep).1,
    fun _ => ⟨rfl, rfl⟩⟩

/-- Theorem 6: Once the server request is terminal (`done`/`rejected`/`superseded`),
`workerFallbackResolve` drops any pending fallback without mutating `req`, and
every step preserves the terminal server state. -/
theorem fallback_preserves_holder_answer {clP rqP wdP wrP : Params} {s : JointState}
    (hr : Path (JointStep clP rqP wdP wrP) initJoint s)
    (hTerm : s.req.st = 3 ∨ s.req.st = 4 ∨ s.req.st = 5)
    (hFb : s.replay.attempt = 2) :
    step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"fallbackResolve", []⟩ =
      some (WorkerAnswerReplay.enc { s.replay with attempt := 0, fbUsed := false }) := by
  have hne0 := (joint_invariant hr).terminalNotActiveNote hTerm
  exact (WorkerAnswerReplay.fallback_requires_non_rebuilt_result_and_active_note wrP s.replay).2 hFb hne0

private theorem clear_replay_after_terminal {clP rqP wdP wrP : Params} {s : JointState}
    (hi : JointInv clP rqP wdP wrP s)
    (hTerm : s.req.st = 3 ∨ s.req.st = 4 ∨ s.req.st = 5) :
    ∃ s', Path (JointStep clP rqP wdP wrP) s s' ∧ s'.req = s.req ∧ s'.replay.attempt = 0 := by
  have hne0 : s.req.st ≠ 0 := by rcases hTerm with h | h | h <;> omega
  have hSrvNe0 : s.replay.srv ≠ 0 := hi.terminalNotActiveNote hTerm
  obtain ⟨rz, hrz, hattLt, _, _⟩ := WorkerAnswerReplay.shape (WorkerAnswerReplay.reachable_inv hi.replayReach).1
  obtain rfl := WorkerAnswerReplay.enc_inj hrz
  match ha : s.replay.attempt, hattLt with
  | 0, _ => exact ⟨s, .nil s, rfl, ha⟩
  | 1, _ =>
    let wr' : WorkerAnswerReplay.War := { s.replay with
      attempt := 0, rebuilt := false, fbUsed := false,
      closedRej := s.replay.closedRej || decide (s.replay.openKind = 2) }
    have hDrop : step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"settleDrop", []⟩ = some (WorkerAnswerReplay.enc wr') := by
      rw [WorkerAnswerReplay.step_settleDrop]; simp [ha, wr']
    exact ⟨{ s with replay := wr' }, .cons (.workerSettleDrop hne0 hDrop) (.nil _), rfl, rfl⟩
  | 2, _ =>
    let wr' : WorkerAnswerReplay.War := { s.replay with attempt := 0, fbUsed := false }
    have hFb : step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"fallbackResolve", []⟩ = some (WorkerAnswerReplay.enc wr') := by
      rw [WorkerAnswerReplay.step_fallbackResolve]; simp [ha, hSrvNe0, wr']
    exact ⟨{ s with replay := wr' }, .cons (.workerFallbackResolve hne0 hFb) (.nil _), rfl, rfl⟩

/-- Theorem 7: Under explicit external TCB assumptions, every reachable created
collaboration request has a finite authorized suffix converging to a server
terminal state (`done`/`rejected`/`superseded`) with the local replay table
empty (`replay.attempt = 0`). -/
theorem every_reachable_request_converges {clP rqP wdP wrP : Params} {s : JointState}
    (hTCB : ExternalTCB rqP s.req.rev)
    (hr : Path (JointStep clP rqP wdP wrP) initJoint s) (hCreated : s.req.st ≠ 0) :
    ∃ s', Path (JointStep clP rqP wdP wrP) s s' ∧
      (s'.req.st = 3 ∨ s'.req.st = 4 ∨ s'.req.st = 5) ∧ s'.replay.attempt = 0 := by
  have hi := joint_invariant hr
  obtain ⟨rz, hrz, hrstLt, hrevle, htgenle, hprevle⟩ := ServerRequest.shape (reachable_conforms ServerRequest.wellTyped hi.reqReach)
  obtain rfl := ServerRequest.enc_inj hrz
  by_cases hTerm : s.req.st = 3 ∨ s.req.st = 4 ∨ s.req.st = 5
  · obtain ⟨s', hp, hreq, hatt⟩ := clear_replay_after_terminal hi hTerm
    exact ⟨s', hp, by rw [hreq]; exact hTerm, hatt⟩
  · have h12 : s.req.st = 1 ∨ s.req.st = 2 := by omega
    obtain ⟨hcl2, hclg, hdne5, hdne6, hwrne3⟩ := hi.activeClaimMatchesTarget h12
    obtain ⟨cz, hcz, _, hcgenle⟩ := ServerClaim.shape (ServerClaim.reachable_inv hi.claimReach).1
    obtain rfl := ServerClaim.enc_inj hcz
    have hW : step SC clP (ServerClaim.enc s.claim) ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ =
        some (ServerClaim.enc s.claim) := by
      rw [ServerClaim.step_write]; simp [hcgenle, ServerClaim.Holder, hcl2]
    have hRqDone : step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 3, natV 0, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc { s.req with st := 3, rev := s.req.rev + 1 }) := by
      rw [ServerRequest.step_answer]
      have hne5 : s.req.st ≠ 5 := by omega
      have hne34 : ¬(s.req.st = 3 ∨ s.req.st = 4) := by omega
      simp [hclg, htgenle, hprevle, hTCB.revHeadroom, ServerRequest.AnsChecks, ServerRequest.SameAns,
        hCreated, hne5, hne34]
    have hWdFin : step WD wdP (WorkerDelivery.enc s.deliv) ⟨"holderFinish", []⟩ =
        some (WorkerDelivery.enc { s.deliv with srv := 6, stage := 0 }) := by
      rw [WorkerDelivery.step_holderFinish]; simp [hdne5, hdne6]
    have hWrDone : step WAR wrP (WorkerAnswerReplay.enc s.replay) ⟨"holderDone", []⟩ =
        some (WorkerAnswerReplay.enc { s.replay with srv := 3 }) := by
      rw [WorkerAnswerReplay.step_holderDone]; simp [hwrne3]
    let s1 : JointState := { s with
      req := { s.req with st := 3, rev := s.req.rev + 1 },
      deliv := { s.deliv with srv := 6, stage := 0 },
      replay := { s.replay with srv := 3 },
      noteKind := .holderNote }
    have hs1 : JointStep clP rqP wdP wrP s s1 :=
      .holderAnswerTerminal 3 (.inl rfl) hW hRqDone (by simp [hdne5, hdne6, hWdFin]) (by simp [hwrne3, hWrDone])
    have hi1 : JointInv clP rqP wdP wrP s1 := jointStep_preserves_inv hi hs1
    obtain ⟨s2, hp2, hreq2, hatt2⟩ := clear_replay_after_terminal hi1 (.inl rfl)
    exact ⟨s2, .cons hs1 hp2, by rw [hreq2]; exact .inl rfl, hatt2⟩

/-! ## Six non-empty reachability witnesses -/

private def pBig : Params := fun _ => 8
private def p2 : Params := fun _ => 2

private def sOpen : JointState :=
  { initJoint with claim := ⟨true, 2, 1, true⟩, req := ⟨1, 1, 1, false, 0⟩ }

private theorem step_init_to_open : Path (JointStep pBig pBig p2 pBig) initJoint sOpen := by
  let s1 : JointState := { initJoint with claim := ⟨true, 2, 1, true⟩ }
  have h1 : JointStep pBig pBig p2 pBig initJoint s1 :=
    .claimTask rfl (by rw [ServerClaim.step_claim]; rfl)
  have h2 : JointStep pBig pBig p2 pBig s1 sOpen :=
    .createRequest false 0
      (by rw [ServerClaim.step_standing]; simp [ServerClaim.Standing, pBig, s1])
      (by rw [ServerRequest.step_create]; simp [pBig, s1, initJoint])
  exact .cons h1 (.cons h2 (.nil _))

private def sReserved : JointState :=
  { sOpen with req := ⟨2, 2, 1, false, 0⟩, deliv := ⟨1, false, 1, 0⟩, noteKind := .reserved }

private theorem step_open_to_reserved : Path (JointStep pBig pBig p2 pBig) sOpen sReserved := by
  have hCand := WorkerGuards.candidateFilter_spec pBig wgZero 0 (by decide) false true false
  have hW : step SC pBig (ServerClaim.enc sOpen.claim) ⟨"write", [natV 1, natV 1, boolV false]⟩ =
      some (ServerClaim.enc sOpen.claim) := by rw [ServerClaim.step_write]; simp [ServerClaim.Holder, pBig, sOpen]
  have hRq : step SR pBig (ServerRequest.enc sOpen.req)
      ⟨"answer", [boolV true, natV 1, enumV 2, natV 1, boolV false, boolV true, natV 0]⟩ =
      some (ServerRequest.enc ⟨2, 2, 1, false, 0⟩) := by
    rw [ServerRequest.step_answer]; simp [ServerRequest.AnsChecks, ServerRequest.SameAns, pBig, sOpen]
  have hWd : step WD p2 (WorkerDelivery.enc sOpen.deliv) ⟨"reserve", []⟩ =
      some (WorkerDelivery.enc ⟨1, false, 1, 0⟩) := by rw [WorkerDelivery.step_reserve]; rfl
  exact .cons (.workerReserve hCand rfl hW hRq hWd) (.nil _)

private def sPrompted : JointState :=
  { sReserved with deliv := ⟨1, true, 3, 1⟩ }

private theorem step_reserved_to_prompted : Path (JointStep pBig pBig p2 pBig) sReserved sPrompted := by
  let sM : JointState := { sReserved with deliv := ⟨1, true, 2, 0⟩ }
  have hM : JointStep pBig pBig p2 pBig sReserved sM :=
    .workerMarkDelivered (by decide) (by rw [WorkerDelivery.step_markDelivered]; rfl)
  have hT : JointStep pBig pBig p2 pBig sM sPrompted :=
    .workerTypePrompt true (by decide) (by rw [WorkerDelivery.step_typePrompt p2 _ true]; rfl)
  exact .cons hM (.cons hT (.nil _))

theorem witness_normal_deliver_typed_ack_holder_done :
    ∃ s, Path (JointStep pBig pBig p2 pBig) initJoint s ∧
      s.req.st = 3 ∧ s.deliv.typedCount = 1 ∧ s.replay.attempt = 0 := by
  have hp := Path.trans (Path.trans step_init_to_open step_open_to_reserved) step_reserved_to_prompted
  let sSA : JointState := { sPrompted with replay := ⟨1, 1, false, false, false, false, 0⟩ }
  have hSA : JointStep pBig pBig p2 pBig sPrompted sSA :=
    .workerSubmitAck (by decide) rfl (by rw [WorkerAnswerReplay.step_submit pBig _ 1 (by decide)]; rfl)
  have hCls := WorkerGuards.answerSendClassify_spec pBig wgZero true 0 (by decide) true 1 (by decide) false
  let sAck : JointState := { sSA with
    req := ⟨2, 3, 1, false, 0⟩, deliv := ⟨4, true, 0, 1⟩,
    replay := ⟨0, 1, false, false, false, false, 1⟩, noteKind := .acked }
  have hAck : JointStep pBig pBig p2 pBig sSA sAck :=
    .workerSendAckOk ⟨rfl, rfl⟩ hCls rfl
      (by rw [ServerClaim.step_write]; simp [ServerClaim.Holder, pBig, sSA, sPrompted, sReserved, sOpen])
      (by rw [ServerRequest.step_answer]; simp [ServerRequest.AnsChecks, ServerRequest.SameAns, pBig, sSA, sPrompted, sReserved, sOpen])
      (by rw [WorkerDelivery.step_recordAck]; rfl)
      (by rw [WorkerAnswerReplay.step_sendOk pBig _ (by decide)]; rfl)
  let sDone : JointState := { sAck with
    req := ⟨3, 4, 1, false, 0⟩, deliv := ⟨6, true, 0, 1⟩,
    replay := ⟨0, 1, false, false, false, false, 3⟩, noteKind := .holderNote }
  have hDone : JointStep pBig pBig p2 pBig sAck sDone :=
    .holderAnswerTerminal 3 (.inl rfl)
      (by rw [ServerClaim.step_write]; simp [ServerClaim.Holder, pBig, sAck, sSA, sPrompted, sReserved, sOpen])
      (by rw [ServerRequest.step_answer]; simp [ServerRequest.AnsChecks, ServerRequest.SameAns, pBig, sAck, sSA, sPrompted, sReserved, sOpen])
      (by simp [sAck]; rw [WorkerDelivery.step_holderFinish]; rfl)
      (by simp [sAck]; rw [WorkerAnswerReplay.step_holderDone]; rfl)
  exact ⟨sDone, Path.trans hp (.cons hSA (.cons hAck (.cons hDone (.nil _)))), rfl, rfl, rfl⟩

theorem witness_crash_before_mark_resumes_and_completes :
    ∃ s, Path (JointStep pBig pBig p2 pBig) initJoint s ∧
      s.deliv.delivered = true ∧ s.deliv.typedCount = 1 ∧ s.deliv.stage = 3 := by
  have hp := Path.trans step_init_to_open step_open_to_reserved
  obtain ⟨s', hp', hd, ht, hs⟩ :=
    crash_before_mark_safely_resumes hp rfl rfl ⟨rfl, rfl, rfl⟩ (by decide)
  exact ⟨s', Path.trans hp hp', hd, ht, hs⟩

theorem witness_crash_after_mark_suppresses_and_holder_finishes :
    ∃ s, Path (JointStep pBig pBig p2 pBig) initJoint s ∧
      s.deliv.delivered = true ∧ s.deliv.typedCount = 0 ∧ s.req.st = 3 := by
  have hp := Path.trans step_init_to_open step_open_to_reserved
  let sM : JointState := { sReserved with deliv := ⟨1, true, 2, 0⟩ }
  have hM : JointStep pBig pBig p2 pBig sReserved sM :=
    .workerMarkDelivered (by decide) (by rw [WorkerDelivery.step_markDelivered]; rfl)
  let sR : JointState := { sM with deliv := ⟨1, true, 0, 0⟩ }
  have hR : JointStep pBig pBig p2 pBig sM sR :=
    .workerRestart (WorkerDelivery.step_workerRestart p2 sM.deliv) (WorkerAnswerReplay.step_workerRestart pBig sM.replay)
  let sDone : JointState := { sR with
    req := ⟨3, 3, 1, false, 0⟩, deliv := ⟨6, true, 0, 0⟩,
    replay := { sR.replay with srv := 3 }, noteKind := .holderNote }
  have hDone : JointStep pBig pBig p2 pBig sR sDone :=
    .holderAnswerTerminal 3 (.inl rfl)
      (by rw [ServerClaim.step_write]; simp [ServerClaim.Holder, pBig, sR, sM, sReserved, sOpen])
      (by rw [ServerRequest.step_answer]; simp [ServerRequest.AnsChecks, ServerRequest.SameAns, pBig, sR, sM, sReserved, sOpen])
      (by simp [sR]; rw [WorkerDelivery.step_holderFinish]; rfl)
      (by simp [sR, sM, sReserved, sOpen, initJoint]; rw [WorkerAnswerReplay.step_holderDone]; rfl)
  exact ⟨sDone, Path.trans hp (.cons hM (.cons hR (.cons hDone (.nil _)))), rfl, rfl, rfl⟩

theorem witness_legacy_reservation_untyped_holder_finishes :
    ∃ s, Path (JointStep pBig pBig p2 pBig) initJoint s ∧
      s.deliv.typedCount = 0 ∧ s.req.st = 3 := by
  have hSkip := WorkerGuards.candidateFilter_spec pBig wgZero 1 (by decide) false true false
  let sLeg : JointState := { sOpen with req := ⟨2, 2, 1, false, 0⟩, deliv := ⟨2, false, 0, 0⟩, noteKind := .legacyReserved }
  have hLeg : JointStep pBig pBig p2 pBig sOpen sLeg :=
    .seedLegacyReservation
      (by rw [ServerClaim.step_write]; simp [ServerClaim.Holder, pBig, sOpen])
      (by rw [ServerRequest.step_answer]; simp [ServerRequest.AnsChecks, ServerRequest.SameAns, pBig, sOpen])
      (by rw [WorkerDelivery.step_seedLegacy]; rfl) hSkip rfl
  let sDone : JointState := { sLeg with
    req := ⟨3, 3, 1, false, 0⟩, deliv := ⟨6, false, 0, 0⟩,
    replay := { sLeg.replay with srv := 3 }, noteKind := .holderNote }
  have hDone : JointStep pBig pBig p2 pBig sLeg sDone :=
    .holderAnswerTerminal 3 (.inl rfl)
      (by rw [ServerClaim.step_write]; simp [ServerClaim.Holder, pBig, sLeg, sOpen])
      (by rw [ServerRequest.step_answer]; simp [ServerRequest.AnsChecks, ServerRequest.SameAns, pBig, sLeg, sOpen])
      (by simp [sLeg]; rw [WorkerDelivery.step_holderFinish]; rfl)
      (by simp [sLeg, sOpen, initJoint]; rw [WorkerAnswerReplay.step_holderDone]; rfl)
  exact ⟨sDone, Path.trans step_init_to_open (.cons hLeg (.cons hDone (.nil _))), rfl, rfl⟩

theorem witness_fallback_dropped_after_holder_done :
    ∃ s, Path (JointStep pBig pBig p2 pBig) initJoint s ∧
      s.req.st = 3 ∧ s.replay.attempt = 0 ∧ s.replay.srv = 3 := by
  have hp := Path.trans (Path.trans step_init_to_open step_open_to_reserved) step_reserved_to_prompted
  let sSA : JointState := { sPrompted with replay := ⟨1, 1, false, false, false, false, 0⟩ }
  have hSA : JointStep pBig pBig p2 pBig sPrompted sSA :=
    .workerSubmitAck (by decide) rfl (by rw [WorkerAnswerReplay.step_submit pBig _ 1 (by decide)]; rfl)
  have hRef := WorkerGuards.answerRefusalClassify_spec pBig wgZero true false 0 (by decide)
  have hCls := WorkerGuards.answerSendClassify_spec pBig { wgZero with refusal := 1 } false 1 (by decide) true 1 (by decide) false
  let sFb : JointState := { sSA with replay := ⟨2, 1, false, false, false, false, 0⟩ }
  have hFb : JointStep pBig pBig p2 pBig sSA sFb :=
    .workerAckRevConflictFallback (by decide) hRef rfl hCls rfl (by rw [WorkerAnswerReplay.step_sendRevConflict]; rfl)
  let sHD : JointState := { sFb with
    req := ⟨3, 3, 1, false, 0⟩, deliv := ⟨6, true, 0, 1⟩,
    replay := ⟨2, 1, false, false, false, false, 3⟩, noteKind := .holderNote }
  have hHD : JointStep pBig pBig p2 pBig sFb sHD :=
    .holderAnswerTerminal 3 (.inl rfl)
      (by rw [ServerClaim.step_write]; simp [ServerClaim.Holder, pBig, sFb, sSA, sPrompted, sReserved, sOpen])
      (by rw [ServerRequest.step_answer]; simp [ServerRequest.AnsChecks, ServerRequest.SameAns, pBig, sFb, sSA, sPrompted, sReserved, sOpen])
      (by simp [sFb, sSA, sPrompted]; rw [WorkerDelivery.step_holderFinish]; rfl)
      (by simp [sFb]; rw [WorkerAnswerReplay.step_holderDone]; rfl)
  let sEnd : JointState := { sHD with replay := ⟨0, 1, false, false, false, false, 3⟩ }
  have hRes : JointStep pBig pBig p2 pBig sHD sEnd :=
    .workerFallbackResolve (by decide) (by rw [WorkerAnswerReplay.step_fallbackResolve]; rfl)
  exact ⟨sEnd, Path.trans hp (.cons hSA (.cons hFb (.cons hHD (.cons hRes (.nil _))))), rfl, rfl, rfl⟩

theorem witness_restart_rebuild_replays_without_mutation_and_converges :
    ∃ s, Path (JointStep pBig pBig p2 pBig) initJoint s ∧
      s.req.st = 3 ∧ s.replay.tableRebuilt = true ∧ s.replay.attempt = 0 := by
  have hp := Path.trans (Path.trans step_init_to_open step_open_to_reserved) step_reserved_to_prompted
  let sSA : JointState := { sPrompted with replay := ⟨1, 1, false, false, false, false, 0⟩ }
  have hSA : JointStep pBig pBig p2 pBig sPrompted sSA :=
    .workerSubmitAck (by decide) rfl (by rw [WorkerAnswerReplay.step_submit pBig _ 1 (by decide)]; rfl)
  have hCls := WorkerGuards.answerSendClassify_spec pBig wgZero true 0 (by decide) true 1 (by decide) false
  let sAck : JointState := { sSA with
    req := ⟨2, 3, 1, false, 0⟩, deliv := ⟨4, true, 0, 1⟩,
    replay := ⟨0, 1, false, false, false, false, 1⟩, noteKind := .acked }
  have hAck : JointStep pBig pBig p2 pBig sSA sAck :=
    .workerSendAckOk ⟨rfl, rfl⟩ hCls rfl
      (by rw [ServerClaim.step_write]; simp [ServerClaim.Holder, pBig, sSA, sPrompted, sReserved, sOpen])
      (by rw [ServerRequest.step_answer]; simp [ServerRequest.AnsChecks, ServerRequest.SameAns, pBig, sSA, sPrompted, sReserved, sOpen])
      (by rw [WorkerDelivery.step_recordAck]; rfl)
      (by rw [WorkerAnswerReplay.step_sendOk pBig _ (by decide)]; rfl)
  let sRst : JointState := { sAck with deliv := ⟨4, true, 0, 1⟩, replay := ⟨0, 1, false, false, false, false, 1⟩ }
  have hRst : JointStep pBig pBig p2 pBig sAck sRst :=
    .workerRestart (WorkerDelivery.step_workerRestart p2 sAck.deliv) (WorkerAnswerReplay.step_workerRestart pBig sAck.replay)
  let sReb : JointState := { sRst with replay := ⟨1, 1, true, false, false, true, 1⟩ }
  have hReb : JointStep pBig pBig p2 pBig sRst sReb :=
    .workerRebuild (by decide) (by rw [WorkerAnswerReplay.step_rebuild]; rfl)
  let sRep : JointState := { sReb with replay := ⟨0, 1, false, false, false, true, 1⟩ }
  have hRep : JointStep pBig pBig p2 pBig sReb sRep :=
    .workerSendRebuiltReceipt (by decide) rfl (by rw [WorkerAnswerReplay.step_sendOk pBig _ (by decide)]; rfl)
  let sDone : JointState := { sRep with
    req := ⟨3, 4, 1, false, 0⟩, deliv := ⟨6, true, 0, 1⟩,
    replay := ⟨0, 1, false, false, false, true, 3⟩, noteKind := .holderNote }
  have hDone : JointStep pBig pBig p2 pBig sRep sDone :=
    .holderAnswerTerminal 3 (.inl rfl)
      (by rw [ServerClaim.step_write]; simp [ServerClaim.Holder, pBig, sRep, sReb, sRst, sAck, sSA, sPrompted, sReserved, sOpen])
      (by rw [ServerRequest.step_answer]; simp [ServerRequest.AnsChecks, ServerRequest.SameAns, pBig, sRep, sReb, sRst, sAck, sSA, sPrompted, sReserved, sOpen])
      (by simp [sRep, sReb, sRst]; rw [WorkerDelivery.step_holderFinish]; rfl)
      (by simp [sRep]; rw [WorkerAnswerReplay.step_holderDone]; rfl)
  exact ⟨sDone, Path.trans hp (.cons hSA (.cons hAck (.cons hRst (.cons hReb (.cons hRep (.cons hDone (.nil _))))))), rfl, rfl, rfl⟩

/-! ## Negative controls -/

/-- Unguarded typing relation that types BEFORE calling `markDelivered`. -/
inductive TypeBeforeMarkStep : JointState → JointState → Prop where
  | base {s s' : JointState} (h : JointStep pBig pBig p2 pBig s s') : TypeBeforeMarkStep s s'
  | typeUnmarked {s : JointState} (hStg : s.deliv.stage = 1) (hUnmarked : s.deliv.delivered = false) :
      TypeBeforeMarkStep s { s with deliv := { s.deliv with typedCount := s.deliv.typedCount + 1 } }

/-- Negative control 1: Typing before persisting `delivered = true` lets a crash
and restart resume `reservedUntyped` and type a second time (`typedCount = 2`). -/
theorem neg_type_before_mark_allows_duplicate_typing :
    ∃ s, Path TypeBeforeMarkStep initJoint s ∧ s.deliv.typedCount = 2 := by
  have lift : ∀ {a b}, Path (JointStep pBig pBig p2 pBig) a b → Path TypeBeforeMarkStep a b := by
    intro a b h
    induction h with
    | nil _ => exact .nil _
    | cons hs _ ih => exact .cons (.base hs) ih
  have hp := lift (Path.trans step_init_to_open step_open_to_reserved)
  let s1 : JointState := { sReserved with deliv := ⟨1, false, 1, 1⟩ }
  have h1 : TypeBeforeMarkStep sReserved s1 := .typeUnmarked rfl rfl
  let s2 : JointState := { s1 with deliv := ⟨1, false, 0, 1⟩ }
  have h2 : TypeBeforeMarkStep s1 s2 :=
    .base (.workerRestart (WorkerDelivery.step_workerRestart p2 s1.deliv) (WorkerAnswerReplay.step_workerRestart pBig s1.replay))
  have hCand := WorkerGuards.candidateFilter_spec pBig wgZero 1 (by decide) true true false
  let s3 : JointState := { s2 with deliv := ⟨1, false, 1, 1⟩ }
  have h3 : TypeBeforeMarkStep s2 s3 :=
    .base (.workerResume rfl hCand rfl
      (by rw [ServerClaim.step_write]; simp [ServerClaim.Holder, pBig, s2, s1, sReserved, sOpen])
      (by rw [ServerRequest.step_answerSame]; simp [ServerRequest.AnsChecks, ServerRequest.SameAns, pBig, s2, s1, sReserved, sOpen])
      (by rw [WorkerDelivery.step_resume]; rfl))
  let s4 : JointState := { s3 with deliv := ⟨1, false, 1, 2⟩ }
  have h4 : TypeBeforeMarkStep s3 s4 := .typeUnmarked rfl rfl
  exact ⟨s4, Path.trans hp (.cons h1 (.cons h2 (.cons h3 (.cons h4 (.nil _))))), rfl⟩

/-- Unguarded replay relation that omits `!rebuilt` on fallback, allowing a
rebuilt attempt to refresh its `ExpectedRevision` and mutate the server request. -/
inductive RebuiltFallbackStep : JointState → JointState → Prop where
  | base {s s' : JointState} (h : JointStep pBig pBig p2 pBig s s') : RebuiltFallbackStep s s'
  | rebuiltMutate {s : JointState} (hReb : s.replay.rebuilt = true) (hOpen : s.req.st = 2) :
      RebuiltFallbackStep s { s with req := { s.req with rev := s.req.rev + 1 }, noteKind := .acked }

/-- Negative control 2: Dropping the `!rebuilt` guard lets a rebuilt startup
attempt mutate `req.rev` after a worker restart, violating zero server mutation. -/
theorem neg_rebuilt_fallback_would_mutate_server :
    ∃ s1 s2, Path (JointStep pBig pBig p2 pBig) initJoint s1 ∧
      s1.replay.rebuilt = true ∧ RebuiltFallbackStep s1 s2 ∧ s2.req.rev ≠ s1.req.rev := by
  have hp := Path.trans (Path.trans step_init_to_open step_open_to_reserved) step_reserved_to_prompted
  let sRst : JointState := { sPrompted with deliv := ⟨1, true, 0, 1⟩, replay := ⟨0, 0, false, false, false, false, 0⟩ }
  have hRst : JointStep pBig pBig p2 pBig sPrompted sRst :=
    .workerRestart (WorkerDelivery.step_workerRestart p2 sPrompted.deliv) (WorkerAnswerReplay.step_workerRestart pBig sPrompted.replay)
  let sReb : JointState := { sRst with replay := ⟨1, 0, true, false, false, true, 0⟩ }
  have hReb : JointStep pBig pBig p2 pBig sRst sReb :=
    .workerRebuild (by decide) (by rw [WorkerAnswerReplay.step_rebuild]; rfl)
  let sMut : JointState := { sReb with req := { sReb.req with rev := sReb.req.rev + 1 }, noteKind := .acked }
  exact ⟨sReb, sMut, Path.trans hp (.cons hRst (.cons hReb (.nil _))), rfl, .rebuiltMutate rfl rfl, by decide⟩

def audited : List Lean.Name := [
  ``joint_invariant,
  ``at_most_once_typing,
  ``crash_after_mark_never_retypes,
  ``crash_before_mark_safely_resumes,
  ``legacy_reservation_never_typed,
  ``rebuild_never_mutates_server_request,
  ``fallback_preserves_holder_answer,
  ``every_reachable_request_converges,
  ``witness_normal_deliver_typed_ack_holder_done,
  ``witness_crash_before_mark_resumes_and_completes,
  ``witness_crash_after_mark_suppresses_and_holder_finishes,
  ``witness_legacy_reservation_untyped_holder_finishes,
  ``witness_fallback_dropped_after_holder_done,
  ``witness_restart_rebuild_replays_without_mutation_and_converges,
  ``neg_type_before_mark_allows_duplicate_typing,
  ``neg_rebuilt_fallback_would_mutate_server
]

end KanderFormal.Proofs.WorkerRequestProgress
