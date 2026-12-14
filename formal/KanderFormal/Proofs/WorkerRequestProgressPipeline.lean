import KanderFormal.Proofs.WorkerRequestInv

namespace KanderFormal.Proofs.WorkerRequestProgress

open KanderFormal KanderFormal.Proofs.Scalar

private def accepted (r : ServerRequest.Rq) : ServerRequest.Rq :=
  { r with st := 2, rev := r.rev + 1 }

private theorem answer_accepted (p : Params) (r : ServerRequest.Rq) (g : Nat)
    (ha : r.st = 1 ∨ r.st = 2) (ht : r.tgen = g) (hg : g ≤ p "maxGen")
    (hc : r.prev ≤ p "maxRev") (hr : r.rev + 1 ≤ p "maxRev") :
    step SR p (ServerRequest.enc r)
      ⟨"answer", [boolV true, natV g, enumV 2, natV r.rev, boolV false, boolV true, natV r.prev]⟩ =
        some (ServerRequest.enc (accepted r)) := by
  rw [ServerRequest.step_answer]
  have hcheck : ServerRequest.AnsChecks r true g 2 r.rev true r.prev :=
    ⟨by decide, rfl, by omega, ht, by omega, .inr rfl, .inr ⟨rfl, rfl⟩⟩
  rw [ite_eq_left ⟨hg, by decide, by omega, hc, hr, hcheck, fun h => Bool.noConfusion h.2, by omega⟩]
  rfl

/-- A clean local delivery and two free send slots. Other metadata, proposal
kind, revision, generation and the rejection slot are unconstrained. -/
structure DeliveryReady (s : JointState) : Prop where
  openRequest : s.req.st = 1
  idle : s.deliv = ⟨0, false, 0, 0⟩
  typed : s.typedSlot.war = initWar
  result : s.resultSlot.war = initWar

/-- Seven consecutive joint transitions expose every milestone. The submitted
attempts and both retained receipts carry the previous server revision. -/
def DeliveredThrough (clP rqP wdP wrP : Params) (s ack : JointState) : Prop :=
  let edge := JointStep clP rqP wdP wrP
  ack.req.rev = s.req.rev + 3 ∧ ack.req.st = 2 ∧ ack.deliv.srv = 4 ∧
  ∃ reserve mark prompt sendT typed sendA,
    edge s reserve ∧ reserve.noteKind = .reserved ∧ reserve.deliv.stage = 1 ∧
    edge reserve mark ∧ mark.deliv.delivered = true ∧ mark.deliv.stage = 2 ∧
    edge mark prompt ∧ prompt.deliv.stage = 3 ∧ prompt.deliv.typedCount = 1 ∧
    edge prompt sendT ∧ sendT.typedSlot.war.attempt = 1 ∧ sendT.typedSlot.expRev = s.req.rev + 1 ∧
    edge sendT typed ∧ typed.noteKind = .typed ∧ typed.typedReceipt = ⟨.contentKey, s.req.rev + 1, true⟩ ∧
    edge typed sendA ∧ sendA.resultSlot.war.attempt = 1 ∧ sendA.resultSlot.expRev = s.req.rev + 2 ∧
    edge sendA ack ∧ ack.noteKind = .acked ∧ ack.resultReceipt = ⟨.contentKey, s.req.rev + 2, true⟩

theorem DeliveredThrough.path {clP rqP wdP wrP : Params} {s a : JointState}
    (h : DeliveredThrough clP rqP wdP wrP s a) : Path (JointStep clP rqP wdP wrP) s a := by
  obtain ⟨_, _, _, _, _, _, e1, -, -, e2, -, -, e3, -, -, e4, -, -, e5, -, -, e6, -, -, e7, -⟩ := h.2.2.2
  exact .cons e1 (.cons e2 (.cons e3 (.cons e4 (.cons e5 (.cons e6 (.cons e7 (.nil _)))))))

set_option maxHeartbeats 1000000 in
theorem ready_request_reaches_ack {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s)
    (ready : DeliveryReady s) (hTyped : 0 < wdP "maxTyped") (hr : s.req.rev + 3 ≤ rqP "maxRev") :
    ∃ a, DeliveredThrough clP rqP wdP wrP s a := by
  have hi := reachable_joint_inv hp
  obtain ⟨hCs, hCg, -⟩ := hi.activeClaimMatchesTarget (.inl ready.openRequest)
  obtain ⟨yc, he, -, hc⟩ := ServerClaim.shape (ServerClaim.reachable_inv hi.claimReach).1
  have := ServerClaim.enc_inj he; subst this
  obtain ⟨yr, he, -, -, ht, hv⟩ := ServerRequest.shape (reachable_conforms ServerRequest.wellTyped hi.reqReach)
  have := ServerRequest.enc_inj he; subst this
  have hg : s.claim.gen ≤ rqP "maxGen" := by omega
  have hw : step SC clP (ServerClaim.enc s.claim)
      ⟨"write", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ =
      some (ServerClaim.enc s.claim) := by
    rw [ServerClaim.step_write]; simp [hc, hCs, ServerClaim.Holder]
  let edge := JointStep clP rqP wdP wrP
  let r := accepted s.req
  let t := accepted r
  let s3 := { s with req := r, deliv := ⟨1, false, 1, 0⟩, lastDeliveredRev := r.rev, noteKind := .reserved }
  have e3 : edge s s3 :=
    JointStep.workerReserve (wg1 := { wgZero with candidate := 1 })
      (by rw [ready.idle, WorkerGuards.candidateFilter_spec wrP wgZero 0 (by decide)]; rfl) rfl hw
      (answer_accepted rqP s.req _ (.inl ready.openRequest) hCg.symm hg hv (by omega))
      (by rw [ready.idle, WorkerDelivery.step_reserve]; rfl)
  let s4 := { s3 with deliv := ⟨1, true, 2, 0⟩ }
  have e4 : edge s3 s4 :=
    JointStep.workerMarkDelivered (Nat.succ_ne_zero 1) (by rw [WorkerDelivery.step_markDelivered]; rfl)
  let s5 := { s4 with deliv := ⟨1, true, 3, 1⟩ }
  have e5 : edge s4 s5 :=
    JointStep.workerTypePrompt true (Nat.succ_ne_zero 1)
      (by rw [WorkerDelivery.step_typePrompt wdP _ true, ite_eq_left ⟨rfl, rfl, hTyped⟩]; rfl)
  let s6 := { s5 with typedSlot := ⟨⟨1, 0, false, false, false, false, 0⟩, r.rev, .contentKey, false⟩ }
  have e6 : edge s5 s6 :=
    JointStep.workerSubmitTyped (Nat.succ_ne_zero 1) rfl
      (by dsimp only [s5, s4, s3]; rw [ready.typed, WorkerAnswerReplay.step_submit wrP _ 0 (by decide)]; rfl)
  let s7 := { s6 with
    req := t, deliv := ⟨3, true, 3, 1⟩, lastDeliveredRev := t.rev, typedSlot := initSlot,
    typedReceipt := ⟨.contentKey, r.rev, true⟩, noteKind := .typed }
  have e7 : edge s6 s7 :=
    JointStep.workerSendTypedOk ⟨rfl, rfl⟩ (wg1 := { wgZero with send := 0 })
      (by rw [WorkerGuards.answerSendClassify_spec wrP wgZero true 0 (by decide) true 0 (by decide) false]; rfl) rfl hw
      (answer_accepted rqP r _ (.inr rfl) hCg.symm hg hv (by dsimp [r, accepted]; omega))
      (by rw [WorkerDelivery.step_recordTyped]; rfl)
      (by rw [WorkerAnswerReplay.step_sendOk wrP _ (show 0 < 4 by decide)]; rfl)
  let s8 := { s7 with resultSlot := ⟨⟨1, 1, false, false, false, false, 0⟩, t.rev, .contentKey, false⟩ }
  have e8 : edge s7 s8 :=
    JointStep.workerSubmitAck (Nat.succ_ne_zero 1) rfl
      (by dsimp only [s7, s6, s5, s4, s3]; rw [ready.result, WorkerAnswerReplay.step_submit wrP _ 1 (by decide)]; rfl)
  let s9 := { s8 with
    req := accepted t, deliv := ⟨4, true, 0, 1⟩,
    resultSlot := ⟨⟨0, 1, false, false, false, false, 1⟩, 0, .none, false⟩,
    resultReceipt := ⟨.contentKey, t.rev, true⟩, noteKind := .acked }
  have e9 : edge s8 s9 :=
    JointStep.workerSendAckOk ⟨rfl, rfl⟩ (wg1 := { wgZero with send := 0 })
      (by rw [WorkerGuards.answerSendClassify_spec wrP wgZero true 0 (by decide) true 1 (by decide) false]; rfl) rfl hw
      (answer_accepted rqP t _ (.inr rfl) hCg.symm hg hv hr)
      (by rw [WorkerDelivery.step_recordAck]; rfl)
      (by rw [WorkerAnswerReplay.step_sendOk wrP _ (show 0 < 4 by decide)]; rfl)
  exact ⟨s9, rfl, rfl, rfl, s3, s4, s5, s6, s7, s8, e3, rfl, rfl, e4, rfl, rfl, e5, rfl, rfl, e6, rfl, rfl,
    e7, rfl, rfl, e8, rfl, rfl, e9, rfl, rfl⟩

end KanderFormal.Proofs.WorkerRequestProgress
