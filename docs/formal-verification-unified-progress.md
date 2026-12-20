# Progress of the task workflow

[UnifiedWorkflowProgress](../formal/KanderFormal/Proofs/UnifiedWorkflowProgress.lean) composes the review, target, residual and completion transitions of [UnifiedStep](../formal/KanderFormal/Proofs/UnifiedWorkflowModel.lean). Progress means existence of a finite continuation under the stated assumptions. It gives no wall-clock bound.

## Phase inputs

The starting state is valid and aligned, with service writes enabled. The completion proof focuses on one review card, a live holder, a current delivery, a frozen contract, no unresolved start-order binding and no previously admitted issue result. The target recovery model numbers its single authorized execution as generation one. The safety and stale-generation checks also apply to later generations.

- `review_from_any_cut` lifts [review progress](../formal/KanderFormal/Proofs/WorkflowProgress.lean) for a single delivery. Each step preserves its original goal. No upload pages are needed.
- `target_from_any_cut` lifts [target recovery](../formal/KanderFormal/Proofs/TargetRewriteProgress.lean) from a reachable client or service cut. It assumes successful merge preparation after stabilization and room for attempts, generations, revisions and calls. Recovery may restart the client.
- `delivery_authority` follows the authorized generation and delivery purpose through the service transitions. The final state has an integrated receipt and verified containment. The target contains the previous head and the client has removed temporary references.

## Confirmation and records

`record_committed` proves that an accepted residual operation creates a recorded card entry. `residual_to_done` composes that write with review and integration recovery, release and the card transition. `single_task_progress` handles a record already present at the cut. Both conclude with the intended task outcome and the unified safety and order alignment invariants.

[The concrete witness](../formal/KanderFormal/Proofs/UnifiedWorkflowWitness.lean) starts with a review card, a published delivery, a fresh ledger and a serving project. It supplies a deterministic ancestry and merge model, writes an explicit empty residual record, and reaches completion for either client restart choice. The [negative checks](../formal/KanderFormal/Proofs/UnifiedWorkflow.lean) exclude a missing residual record and a receipt from a different holder generation.

[Start-order progress](../formal/KanderFormal/Proofs/UnifiedWorkflowProgressOrders.lean) and [request progress](../formal/KanderFormal/Proofs/UnifiedWorkflowProgressRequests.lean) separately lift execution, queue and retry steps and drain finite sets of outstanding work. Their hypotheses include the corresponding service and worker opportunities.

## Admitted issues

The active issue transition requires a delivered task and matching task ID and spec digest. Its review flow and its supplied work evidence have no siblings. [IssueProviderJoint](../formal/KanderFormal/Proofs/IssueProviderJoint.lean) also checks evidence from historical multi-card results, including report changes, withdrawn siblings and cross-record substitutions. [Provider progress](../formal/KanderFormal/Proofs/IssueProviderProgress.lean) needs an available provider, sufficient revision space, and the authorization inputs for the requested outcome.

See [production read-write refinement](formal-verification-unified-refinement.md) for the service projection and trust boundary.
