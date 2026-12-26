import KanderFormal.Semantics
import KanderFormal.Proofs.StartOrder

namespace KanderFormal.Registry

open Lean (Name)

def startOrderEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let n := natV
  [ ⟨"create", []⟩, ⟨"accept", [t]⟩, ⟨"accept", [x]⟩,
    ⟨"claim", [t, t, n 1]⟩, ⟨"claim", [t, t, n 2]⟩, ⟨"claim", [x, t, n 1]⟩, ⟨"claim", [t, x, n 1]⟩,
    ⟨"claim", [t, t, n 0]⟩,
    ⟨"confirm", [n 1]⟩, ⟨"confirm", [n 2]⟩, ⟨"rollback", [n 1]⟩, ⟨"rollback", [n 2]⟩,
    ⟨"supersede", [n 1]⟩, ⟨"supersede", [n 2]⟩,
    ⟨"fail", [t]⟩, ⟨"fail", [x]⟩, ⟨"cancel", []⟩, ⟨"expire", [t]⟩, ⟨"expire", [x]⟩,
    ⟨"hostLost", [t]⟩, ⟨"hostLost", [x]⟩, ⟨"preempt", []⟩ ]

def startOrderTheorems : List Name := [
  ``KanderFormal.Proofs.StartOrder.wellTyped,
  ``KanderFormal.Proofs.StartOrder.retry_accept,
  ``KanderFormal.Proofs.StartOrder.retry_unclaimed,
  ``KanderFormal.Proofs.StartOrder.bound_never_retries,
  ``KanderFormal.Proofs.StartOrder.retry_cancel,
  ``KanderFormal.Proofs.StartOrder.terminal_stable,
  ``KanderFormal.Proofs.StartOrder.claim_spec,
  ``KanderFormal.Proofs.StartOrder.claim_refused,
  ``KanderFormal.Proofs.StartOrder.bind_once,
  ``KanderFormal.Proofs.StartOrder.started_only_confirm,
  ``KanderFormal.Proofs.StartOrder.pending_expires,
  ``KanderFormal.Proofs.StartOrder.unbound_host_lost,
  ``KanderFormal.Proofs.StartOrder.bound_ends,
  ``KanderFormal.Proofs.StartOrder.cancel_spec,
  ``KanderFormal.Proofs.StartOrder.init,
  ``KanderFormal.Proofs.StartOrder.step_inv,
  ``KanderFormal.Proofs.StartOrder.reachable_inv,
  ``KanderFormal.Proofs.StartOrder.reachable_started_bound,
  ``KanderFormal.Proofs.StartOrder.reachable_open_exit
]

end KanderFormal.Registry
