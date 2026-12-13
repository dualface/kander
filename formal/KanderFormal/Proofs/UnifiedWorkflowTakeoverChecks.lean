import KanderFormal.Proofs.UnifiedWorkflowTaskOrderChecks
import KanderFormal.Proofs.UnifiedWorkflowOrderProgressChecks

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement.LostHost
open KanderFormal UnifiedWorkflow MultiTakeoverModel OrderProgressChecks

set_option maxRecDepth 15000
set_option maxHeartbeats 4000000

private def cfg := witnessUnifiedConfig
private def pairCfg := Prefix.config cfg
private def solo := fromUnified cut 100 (fun _ => 130)
private def pair := CoreExamples.pair

private def expire (p : ProdState) := clockCut p (lapseMember p 1 second) 30
private def req (changes : Bool) : TakeoverInput :=
  ⟨2,second.cardRev,1,true,"Reassign lost host",changes⟩

private def replaceHost (c : UnifiedConfig) (p : ProdState) (changes : Bool) :=
  match executeCore c (project p) (.takeover 1 (req changes)) with
  | none => p
  | some m => applyUnifiedToProd p none m.next m.entry

private theorem deadline {c : UnifiedConfig} {p : ProdState}
    (slot : p.controlFiles.multiTakeover.members[1]? = some second)
    (review : p.controlFiles.multiTakeover.review = .intake)
    (due : p.controlFiles.claimExpiresAt second.taskID ≤ p.env.now + 30)
    (published : p.controlFiles.recoveryLeasePending = false)
    (clear : p.boardFiles.issueSys = none) (ready : WritesReady (project p).control) :
    ProdStep c p (expire p) ∧ UnifiedStep c (project p) (project (expire p)) := by
  have expires : step ServerClaim.M (project p).multiTakeover.bounds.claimParams
      (ServerClaim.enc second.claim) ⟨"expire", []⟩ =
      some (ServerClaim.enc {second.claim with live := false}) := by
    rw [ServerClaim.step_expire]; rfl
  have recorded : FinishRecorded (project p).residual (project p).multiTakeover
      (lapseMember p 1 second).multiTakeover := by
    apply FinishRecorded.inl
    intro n hn done
    rcases MultiTakeoverProgress.mem_setSlot_iff hn with rfl | old
    · cases done
    exact ⟨n,old,rfl,done⟩
  have step : UnifiedStep c (project p) (lapseMember p 1 second) :=
    .stepMultiTakeover clear (fun h => (by change p.controlFiles.multiTakeover.review = .reviewed at h; rw [review] at h; cases h))
      (.expireMember slot expires) recorded ready (.expire slot)
  exact ⟨.tickClock 30 (.expire (.member slot expires) due step published),step⟩

private def snapshot (p : ProdState) (orderID : Nat) :=
  match execRead .getStartOrder p {orderID}, execRead .getTaskExecutionRecord p {taskID := 2} with
  | .getStartOrder (.found o), .getTaskExecutionRecord (.found (r, st)) =>
    some (o.taskID,o.order.st,o.order.bgen,r.generation,r.launchRevision,r.boundOrder,st,
      lookup "record" r.ledger,lookup "kind" r.ledger)
  | _, _ => none

private def replacement (changes : Bool) :=
  {second with
    claim := ⟨true,2,2,true⟩, cycleBound := false
    cardRev := if changes then second.cardRev + 1 else second.cardRev}

private def successor := replaceHost cfg (expire solo) true

theorem lost_host_takeover :
    WorkflowProgress.Path (UnifiedStep cfg) witnessInitialUnified (project solo) ∧
    ProdWellFormed cfg solo ∧
    (project solo).multiTakeover.members[1]? = some second ∧
    OpenBinding (orderAt (project solo) 2) ∧
    ProdStep cfg solo (expire solo) ∧
    evalProdWrite cfg (expire solo) (.core (.takeover 1 (req true))) = .accepted successor ∧
    ProdStep cfg (expire solo) successor ∧ ProdWellFormed cfg successor ∧
    successor.controlFiles.multiTakeover.members[1]? = some (replacement true) ∧
    successor.controlFiles.claimExpiresAt 2 = 220 ∧
    snapshot successor 101 = some (2,4,1,2,second.cardRev + 1,false,.pending,some (natV 2),some (enumV 3)) ∧
    (orderAt (project successor) 2).claim = (replacement true).claim ∧
    (orderAt (project successor) 2).execRecord = .ended ∧
    evalProdWrite {cfg with stopVerified := fun _ _ _ _ _ => False} (expire solo)
      (.core (.takeover 1 (req true))) = .accepted successor := by
  have wf : ProdWellFormed cfg solo := fromUnified_wf (unified_safety_invariants bound witnessInitialUnified_inv).1 _ _
  have clock := deadline (c := cfg) (p := solo) rfl rfl (Nat.le_refl 130) rfl rfl live
  have ok : evalProdWrite cfg (expire solo) (.core (.takeover 1 (req true))) = .accepted successor := rfl
  have edge := (core_write_refines ok).1
  exact ⟨bound,wf,rfl,⟨rfl,by decide⟩,clock.1,ok,edge,
    (prod_step_refines_unified (prod_step_refines_unified wf clock.1).1 edge).1,
    rfl,rfl,rfl,rfl,rfl,rfl⟩

theorem sibling_order_untouched :
    let q := expire pair
    let t := replaceHost pairCfg q false
    WorkflowProgress.Path (UnifiedStep pairCfg) CoreExamples.groupSeed (project pair) ∧
    ProdWellFormed pairCfg pair ∧
    (orderAt (project pair) 1).ord = ⟨2,1⟩ ∧ (orderAt (project pair) 2).ord = ⟨2,1⟩ ∧
    ProdStep pairCfg pair q ∧
    evalProdWrite pairCfg q (.core (.takeover 1 (req false))) = .accepted t ∧
    ProdStep pairCfg q t ∧ ProdWellFormed pairCfg t ∧
    t.controlFiles.multiTakeover.members[1]? = some (replacement false) ∧
    snapshot t 102 = some (2,4,1,2,second.cardRev,false,.pending,some (natV 2),some (enumV 3)) ∧
    t.controlFiles.multiTakeover.members[0]? = pair.controlFiles.multiTakeover.members[0]? ∧
    t.controlFiles.control.execution 1 = pair.controlFiles.control.execution 1 ∧
    t.controlFiles.claimExpiresAt 1 = pair.controlFiles.claimExpiresAt 1 ∧
    orderAt (project t) 1 = orderAt (project pair) 1 ∧
    execRead .getStartOrder t {orderID := 101} = execRead .getStartOrder pair {orderID := 101} := by
  intro q t
  obtain ⟨path,wf⟩ := CoreExamples.pair_reached
  have clock := deadline (c := pairCfg) (p := pair) rfl rfl (Nat.le_refl 130) rfl rfl live
  have ok : evalProdWrite pairCfg q (.core (.takeover 1 (req false))) = .accepted t := rfl
  have edge := (core_write_refines ok).1
  exact ⟨path,wf,rfl,rfl,clock.1,ok,edge,
    (prod_step_refines_unified (prod_step_refines_unified wf clock.1).1 edge).1,
    rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩


private def refuse (p : ProdState) (i : Nat) (q : TakeoverInput) :=
  ProdRefused cfg p (.core (.takeover i q)) .invalidTransition p

/-- Reachable failures are evaluated from a live member, the timed-out
member and its successor, with the entire original state on rejection. -/
theorem takeover_refusals :
    let q := req true
    let p := expire solo
    refuse solo 1 q ∧
    refuse p 0 q ∧ refuse p 1 {q with taskID := 1} ∧
    refuse p 1 {q with revision := 0} ∧ refuse p 1 {q with revision := q.revision + 1} ∧
    refuse p 1 {q with generation := 2} ∧ refuse p 1 {q with freshExecution := false} ∧
    refuse p 1 {q with decision := "  "} ∧
    ProdRefused {cfg with takeoverPermit := none} p (.core (.takeover 1 q)) .invalidTransition p ∧
    refuse successor 1 q ∧
    ProdRefused cfg successor (.core (.execute ⟨1,2,1,1,.confirm 1 true false⟩))
      .invalidTransition successor ∧
    ProdRefused cfg successor (.core (.execute ⟨1,2,2,2,.confirm 1 true false⟩))
      .invalidTransition successor :=
  ⟨rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩

private def confirm := CoreWrite.execute ⟨1,2,2,2,.confirm 2 true false⟩
private def confirmed :=
  match executeCore cfg (project successor) confirm with
  | none => successor
  | some m => applyUnifiedToProd successor none m.next m.entry

theorem takeover_confirm :
    evalProdWrite cfg successor (.core confirm) = .accepted confirmed ∧
    ProdStep cfg successor confirmed ∧
    snapshot confirmed 101 = some (2,4,1,2,second.cardRev+1,false,.confirmed,some (natV 2),some (enumV 3)) ∧
    orderAt (project confirmed) 2 = orderAt (project successor) 2 := by
  have ok : evalProdWrite cfg successor (.core confirm) = .accepted confirmed := rfl
  exact ⟨ok,(core_write_refines ok).1,rfl,rfl⟩

private theorem reached :
    WorkflowProgress.Path (UnifiedStep cfg) witnessInitialUnified (project confirmed) := by
  have clock := deadline (c := cfg) (p := solo) rfl rfl (Nat.le_refl 130) rfl rfl live
  have ok : evalProdWrite cfg (expire solo) (.core (.takeover 1 (req true))) = .accepted successor := rfl
  exact bound.append (.cons clock.2 (.cons (core_write_refines ok).2
    (.cons (core_write_refines takeover_confirm.1).2 (.nil _))))

private theorem after_pre :
    UnifiedProgressPreconditions cfg (project confirmed) [.deliver,.cancel,.deliver] none .publishedOnly := by
  refine {pre with stops := ?_, multiTCB := ?_}
  · intro id active
    have read : orderAt (project confirmed) id = if id = 2 then orderAt (project confirmed) 2 else orderAt cut id := by
      by_cases e : id = 2
      · subst id; rw [ite_eq_left rfl]
      rw [ite_eq_right e, onlySecond id e]
      change taskOrder _ _ _ = _
      unfold taskOrder
      split
      · rfl
      change (if id = 2 ∧ _ then _ else if id = 2 ∧ _ then _ else if id = 2 ∧ _ then _ else _) = _
      simp only [e,false_and,↓reduceIte]
      rfl
    rw [read] at active
    split at active
    · cases active.1
    rename_i e
    rw [onlySecond id e] at active
    cases active.1
  · refine .inl ⟨⟨by decide,by decide,by decide,?_⟩,?_⟩
    · intro m hm
      change m ∈ [initSlot 1 .deliver, replacement true, initSlot 3 .cancel, initSlot 4 .deliver] at hm
      simp at hm
      rcases hm with rfl | rfl | rfl | rfl <;> decide
    intro p hp; cases hp

theorem takeover_then_publish :
    let u := project confirmed
    WorkflowProgress.Path (UnifiedStep cfg) witnessInitialUnified u ∧
    ∃ v sys, WorkflowProgress.Path (UnifiedStep cfg) u v ∧
      unifiedOutcomes v = some MultiTakeoverProgress.goals4 ∧
      v.issueSys = some sys ∧ IssueProviderModel.satisfies .publishedOnly sys ∧
      AllOrdersDrained u v := by
  intro u
  have inv := (unified_safety_invariants reached witnessInitialUnified_inv).1
  have pref : UnifiedProgressPrefix cfg u [.deliver,.cancel,.deliver] :=
    ⟨⟨_,fun _ => rfl,reached⟩, rfl, orders_aligned_follow reached ((NoBindings.init (fun _ => rfl)).aligned)⟩
  obtain ⟨v, sys, path, _, orders, _, _, done, _, issue, sat, -⟩ :=
    unified_workflow_progress (u := u) (grant := none) (goal := .publishedOnly)
      inv (FiniteOrders.follow reached (.empty (fun _ => rfl))) (.nil _)
      pref live after_pre.wrTCB after_pre.otherTCB (fun _ => ⟨phase, ⟨after_pre⟩⟩)
      (fun _ eq => by cases eq)
  exact ⟨reached,v,sys,path,done,issue,sat,orders⟩

/-- Every atomic takeover is fenced by the prior execution, the inspected
revision and an expired active holder. The supplied decision cannot turn
a live lease into a lost-host takeover. -/
theorem takeover_contract {lp pm auth mt c f id changes}
    (x : OrderTxn lp pm auth mt c f id) (kind : x.kind = .takeover changes) :
    x.before.claim.live = false ∧ x.after.claim.gen = x.before.claim.gen + 1 ∧
    x.next.ord.st = 4 ∧ x.next.execRecord = .ended ∧
    ∃ (q : TakeoverInput) (old : ExecutionRecord), c.execution id = some old ∧ q.taskID = id ∧ q.revision = x.before.cardRev ∧
      q.generation = x.before.claim.gen ∧ q.freshExecution = true ∧
      q.checked x.before (taskOrder c f id) old = true ∧
      takeoverLedger lp q old = some x.record ∧ revisionOf x.record.ledger = x.after.cardRev := by
  have e := x.effect
  generalize x.kind = k at e kind
  cases e with
  | bind | release => contradiction
  | takeover q old found checked _ closed ended holder handoff aligned =>
    have facts := checked
    simp only [TakeoverInput.checked,Bool.and_eq_true,Bool.not_eq_true',beq_iff_eq] at facts
    simp only [and_assoc] at facts
    obtain ⟨key,_,_,_,_,rev,_,gen,_,_,live,fresh,_⟩ := facts
    exact ⟨live,by rw [holder,gen],closed,ended,q,old,found,key.trans x.identity,rev,gen,fresh,checked,handoff,aligned⟩

def audited : List Lean.Name := [
  ``takeover_contract,
  ``lost_host_takeover,
  ``sibling_order_untouched,
  ``takeover_refusals,
  ``takeover_confirm,
  ``takeover_then_publish]

end KanderFormal.Proofs.UnifiedWorkflowRefinement.LostHost
