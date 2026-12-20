# Unified workflow and production read-write refinement

The [workflow inventory](workflow-entry-coverage.md) maps registered routes, embedded reads and background operations to the [production entry types](../formal/KanderFormal/Proofs/UnifiedWorkflowProdRoutes.lean). It identifies the Go adapters and tests for each entry.

## Task lifecycle and authority

[TaskBoard](../formal/KanderFormal/Proofs/TaskBoard.lean) stores independently owned tasks in task ID order. The board invariant relates each card's column to claim ownership, generation bounds, archival evidence and completion receipts. A spec edit checks the revision, holder (required on claimed `working`/`review` cards and absent on unclaimed `backlog`/`todo` cards), target, `ContractDecision` requirement for frozen contract changes, and digest, tracking `contractDigest` separately from `cardRev` so non-contract edits increment the revision without drifting the contract digest. The receipt key includes the task, holder, token generation, proof scope and path. A later edit preserves the earlier receipt.

[UnifiedStep](../formal/KanderFormal/Proofs/UnifiedWorkflowModel.lean) combines these tasks with control state, execution records, orders, requests, review work, delivery evidence, integration, residual records and issue results. Each mutation needs a kernel decision and the corresponding service facts. Handoff roles are derived from the cards' `handoffTo` links via `BoardState.hasHandoffEdge` (empty by default so ordinary tasks retain standalone ordering and binding routes, supporting multi-edge chains established through `putTaskDocument` via `HandoffLinkEdit`, and preserved unchanged by all claim routes including `OrderTxn`), while the active handoff contract, stop-write and intent state is bound to its `(pred, succ)` pair via `handoffActiveEdge` and start authorizations snapshot structured `HandoffAuthBinding` records (`taskID`, `incomingPred`, `outgoingSucc`, `contractDigest`, `integrationTarget`) in `handoffAuths` verified against the live board (materialized atomically during `HandoffCommit` into a `pending` intent only when `authStatus = none` for a pre-claim authorization matching the active edge, link role, `contractDigest` and `integrationTarget` — never reactivating a drifted `authContractMatch = false`, revoked, pre-link standalone, or contract-drifted authorization after a valid `ContractDecision` spec edit on a `todo` successor, while preserving match across non-contract edits that only increment `cardRev` — checked together with direct predecessor `handed_off` state on successor order creation and claim, and via `handoffActiveEdge` on unbound order release, so neither an active handoff on one edge, an authorization granted for another card, a stale pre-link standalone authorization, nor a contract-drifted authorization can reconcile an intent or auto-order a successor). A predecessor handoff uses the same task generation for the claim release, the handoff contract and superseding any open bound start order of that generation while leaving unrelated orders unchanged; a replay checks the recorded predecessor generation and produces no board or order change. Successor start-order creation allocates a fresh per-task order sequence ID, unbound order release is required on cancel/fail/sweep whenever the handoff intent is ordered, bound successor claims verify exact task, order sequence ID and generation, and unordered claims on a todo card with an open unbound order atomically preempt that order via `StartOrder.preempt`. The [refinement proof](../formal/KanderFormal/Proofs/UnifiedWorkflowRefinement.lean), [handoff-order proof](../formal/KanderFormal/Proofs/UnifiedWorkflowHandoffOrders.lean), [handoff-order witnesses](../formal/KanderFormal/Proofs/UnifiedWorkflowHandoffWitnesses.lean), [handoff authorization witnesses](../formal/KanderFormal/Proofs/UnifiedWorkflowHandoffAuthWitnesses.lean) and [handoff edge/preemption witnesses](../formal/KanderFormal/Proofs/UnifiedWorkflowHandoffEdgeWitnesses.lean) check the revision increment, predecessor release, order transitions, mismatch exclusions and reachable production paths together.

[Order transactions](../formal/KanderFormal/Proofs/UnifiedWorkflowOrderTxn.lean) couple binding, takeover and release to an execution record. The [alignment proof](../formal/KanderFormal/Proofs/UnifiedWorkflowOrderAlignment.lean) establishes that each open binding still refers to a held working card and its execution generation. [Request handoff](../formal/KanderFormal/Proofs/UnifiedWorkflowRequestHandoff.lean) supersedes active requests of an older generation and preserves unrelated tasks, closed requests and requests of the current generation. A retry uses the original scoped receipt.

The [safety theorem](../formal/KanderFormal/Proofs/UnifiedWorkflow.lean) preserves the board, order, request, publication, target, control and issue invariants along any modeled path starting in a valid, aligned state. The [progress companion](formal-verification-unified-progress.md) states the additional hypotheses for completing a task.

## Production model

The [production state](../formal/KanderFormal/Proofs/UnifiedWorkflowProdModel.lean) has five logical surfaces. They describe the source of a value even when multiple surfaces share a SQLite transaction.

| Surface | Contents |
| --- | --- |
| Board | Review material, plan, review actions, residual ledger, attachments and issue evidence |
| Control | Task rows, leases, target state, policy, binding, prepared runs, requests, orders and startup state |
| Task index | Visible task rows with recorded generation, expiry and revision |
| Local journals | Worker and start-order state, event cursor, retention floor, epoch and change hints |
| Environment | Service time, lease duration and provider reachability |

A successful modeled write requires an admitted route, a unified transition, the corresponding renewal binding and the lease and answer gates. [Route actions](../formal/KanderFormal/Proofs/UnifiedWorkflowRouteActions.lean) separate order, publication and worker effects. The projection of a committed write equals the proposed unified state. Clock ticks, refusal and retention changes project to zero business steps. A due expiration is a separate task transition.

The [read model](../formal/KanderFormal/Proofs/UnifiedWorkflowProdViews.lean) selects fields by route and request. It projects request history, documents, review ranges, stored integration receipts, residual lists, orders and event pages. A range requires a sealed history with a recorded batch. A cursor from an earlier epoch, ahead of the server or behind its retention floor resets the stream. Read operations leave all five surfaces unchanged.

`prod_refines_unified_terminal_path` establishes forward simulation and index consistency for finite production paths. `read_write_agreement` proves that selecting a response after such a path agrees with reading the projected state and rebuilding the task index. Negative checks cover stale renewals, cross-task expiry changes, a stale index and duplicate deferred items. These proofs concern the modeled operations. Concrete JSON decoding, adapter control flow, storage and the fidelity of service facts are checked separately.

## External trust boundary

1. **Lean 4 kernel and three standard axioms** are trusted. The audit permits `propext`, `Classical.choice` and `Quot.sound`.
2. **Unverified code/test/vector generators** are checked by regenerating and replaying differential vectors.
3. **OS / filesystem locks, atomic replacement, and hash primitives** supply isolation, persistence and content identity. SQLite transactions must commit atomically.
4. **Physical network, clock, and scheduler liveness** supply eventual communication, valid timestamps and opportunities to resume.
5. **External Git CAS and GitHub issue-provider semantics** supply ancestry, atomic reference updates, issue state and provider responses.
6. **Human and external reviewer decision supply** includes reviewer conclusions, consent and valid operator decisions.

## Coverage checks

[Route tests](../server/routes_test.go) check the registered HTTP routes, Lean constructor names, links and exemptions. The [AST gate](../internal/server/workflow_coverage_gate_test.go) checks action names, mode conditions, selected effect paths and background launches. [Service tests](../internal/server/workflow_read_write_refinement_test.go) compare observable responses against the store. The [Lean audit](../formal/Audit.lean) separately verifies that all production machine definitions are reachable from the unified transition relation.
