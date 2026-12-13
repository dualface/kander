import KanderFormal.Proofs.UnifiedWorkflowModel

namespace KanderFormal.Proofs.UnifiedWorkflow
open KanderFormal MultiTakeoverModel StartOrderWorkerProgress

/-- A lost host cannot acknowledge termination. After the persisted lease
lapses, use the inspected revision and generation, the current execution
fence and the authorized takeover decision. No release ticket is used. -/
def takeoverTxn (cfg : UnifiedConfig) (u : UnifiedState) (i : Nat) (q : TakeoverInput) :
    Option {x : OrderTxn cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
        u.multiTakeover u.control u.startOrder q.taskID // x.kind = .takeover q.changes} := by
  cases cfg.takeoverPermit with
  | none => exact none
  | some permit =>
    cases slot : u.multiTakeover.members[i]? with
    | none => exact none
    | some m =>
      cases found : u.control.execution q.taskID with
      | none => exact none
      | some old =>
        let s := taskOrder u.control u.startOrder q.taskID
        by_cases checked : q.checked m s old = true
        · cases ledger : takeoverLedger cfg.control.ledgerParams q old with
          | none => exact none
          | some record =>
            let pm := cfg.startOrderParams
            let newClaim : ServerClaim.Cl := ⟨true,2,q.generation+1,true⟩
            let rev := txnRevision (.takeover q.changes) m.cardRev
            let n := {m with claim := newClaim, cycleBound := false, cardRev := rev}
            let src := orderSource (.takeover q.changes) s
            let ord : StartOrder.Ord := ⟨4,s.ord.bgen⟩
            let next := {src with claim := newClaim, ord := ord, execRecord := .ended}
            by_cases ok : m.taskID = q.taskID ∧ m.inGroup = true ∧ m.card.col ≠ 4 ∧
                ServerClaim.enc m.claim = ServerClaim.enc src.claim ∧ revisionOf record.ledger = rev ∧
                step ServerClaim.M u.multiTakeover.bounds.claimParams (ServerClaim.enc m.claim)
                  ⟨"takeover",[natV q.generation,boolV true,boolV false,natV 0,natV 0]⟩ =
                  some (ServerClaim.enc newClaim) ∧
                step ServerClaim.M pm (ServerClaim.enc src.claim)
                  ⟨"takeover",[natV src.claim.gen,boolV true,boolV false,natV 0,natV 0]⟩ =
                  some (ServerClaim.enc newClaim) ∧
                src.ord.st = 2 ∧ src.ord.bgen = src.claim.gen ∧ src.ord.bgen ≠ 0 ∧
                step StartOrder.M pm (StartOrder.enc src.ord) ⟨"supersede",[natV src.claim.gen]⟩ =
                  some (StartOrder.enc ord)
            · obtain ⟨key,group,working,same,aligned,hMember,hClaim,accepted,generation,pending,hOrder⟩ := ok
              have expired : m.claim = {s.claim with live := m.claim.live} := by
                have eq : m.claim = {s.claim with live := false} := ServerClaim.enc_inj same
                rw [eq]
              have frame : serviceSlot (.takeover q.changes) m n =
                  {m with claim := newClaim, cycleBound := false} := by
                cases h : q.changes <;> simp [serviceSlot,n,rev,txnRevision,h]
              let x : OrderTxn cfg.control.ledgerParams pm cfg.startOrderAuth
                  u.multiTakeover u.control u.startOrder q.taskID := {
                kind := .takeover q.changes
                index := i
                before := m
                after := n
                next := next
                record := record
                slot := slot
                identity := key
                key := key
                notDone := working
                revision := rfl
                releaseGen := by intro h; cases h
                scope := .lapsed ⟨m,List.mem_of_getElem? slot,key,group,expired⟩
                service := by
                  rw [frame]
                  exact .takeoverMember q.generation 0 0 false slot hMember
                order := .supersedeByTakeover (s := src) permit.down hClaim
                  (by rw [ite_eq_left ⟨accepted,generation,pending⟩]; exact hOrder)
                effect := .takeover q old found checked rfl rfl rfl rfl ledger aligned }
              exact some ⟨x,rfl⟩
            exact none
        exact none

end KanderFormal.Proofs.UnifiedWorkflow
