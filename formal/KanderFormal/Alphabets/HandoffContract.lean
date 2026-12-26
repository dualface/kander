import KanderFormal.Semantics
import KanderFormal.Proofs.HandoffContract

namespace KanderFormal.Registry

open Lean (Name)

def handoffContractEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let n := natV
  [ ⟨"claimHead", [t, t, t]⟩,
    ⟨"claimHead", [x, t, t]⟩,
    ⟨"claimHead", [t, x, t]⟩,
    ⟨"mutateFrozenEdge", []⟩,
    ⟨"commitHandoff", [n 1, t, t, t]⟩,
    ⟨"commitHandoff", [n 2, t, t, t]⟩,
    ⟨"commitHandoff", [n 1, x, t, t]⟩,
    ⟨"replayHandoff", [n 1, t]⟩,
    ⟨"replayHandoff", [n 1, x]⟩,
    ⟨"confirmStopWrite", [t, t]⟩,
    ⟨"confirmStopWrite", [x, t]⟩,
    ⟨"expireStopWrite", []⟩,
    ⟨"grantAuth", [x, t, t, t]⟩,
    ⟨"grantAuth", [t, t, t, t]⟩,
    ⟨"revokeAuth", []⟩,
    ⟨"contractDrift", []⟩,
    ⟨"controlledUpdate", []⟩,
    ⟨"orderSuccessor", [t, x]⟩,
    ⟨"orderSuccessor", [t, t]⟩,
    ⟨"orderSuccessor", [x, t]⟩,
    ⟨"claimSuccessor", [t, x]⟩,
    ⟨"claimSuccessor", [t, t]⟩,
    ⟨"claimSuccessor", [x, x]⟩,
    ⟨"releaseOrder", []⟩,
    ⟨"rollbackSuccessor", []⟩,
    ⟨"predWrite", [n 1]⟩,
    ⟨"predWrite", [n 2]⟩,
    ⟨"predComplete", []⟩,
    ⟨"breakChain", []⟩,
    ⟨"completeTail", [x, t, t, t, x, x]⟩,
    ⟨"completeTail", [t, t, t, t, x, x]⟩,
    ⟨"completeTail", [x, x, t, t, t, t]⟩,
    ⟨"completeTail", [x, x, t, t, x, t]⟩,
    ⟨"completeTail", [x, x, t, t, t, x]⟩,
    ⟨"completeTail", [x, x, t, x, t, t]⟩,
    ⟨"completeTail", [x, x, x, t, t, t]⟩ ]

def handoffContractTheorems : List Name := [
  ``KanderFormal.Proofs.HandoffContract.wellTyped,
  ``KanderFormal.Proofs.HandoffContract.schedule_check,
  ``KanderFormal.Proofs.HandoffContract.schedule_fenced,
  ``KanderFormal.Proofs.HandoffContract.init,
  ``KanderFormal.Proofs.HandoffContract.step_inv,
  ``KanderFormal.Proofs.HandoffContract.reachable_inv,
  ``KanderFormal.Proofs.HandoffContract.mutual_exclusion_wt,
  ``KanderFormal.Proofs.HandoffContract.old_gen_loses_authority_after_handoff,
  ``KanderFormal.Proofs.HandoffContract.unique_successor_no_skip,
  ``KanderFormal.Proofs.HandoffContract.frozen_edges_immutable,
  ``KanderFormal.Proofs.HandoffContract.handed_off_not_complete,
  ``KanderFormal.Proofs.HandoffContract.auto_advance_requires_valid_auth,
  ``KanderFormal.Proofs.HandoffContract.intent_grants_no_wt_write,
  ``KanderFormal.Proofs.HandoffContract.unintegrated_tail_cannot_complete,
  ``KanderFormal.Proofs.HandoffContract.no_delivery_requires_equal_unpublished_chain,
  ``KanderFormal.Proofs.HandoffContract.release_order_and_rollback_allow_retry
]

end KanderFormal.Registry
