# Unified workflow progress

[UnifiedWorkflowProgress.lean](../formal/KanderFormal/Proofs/UnifiedWorkflowProgress.lean)
proves `unified_workflow_progress` for invariant states with reachable
unified, start-order and worker-request prefixes. Uncreated orders and requests remain
unchanged, with no liveness or counter assumptions for absent work. Existing
orders settle and existing requests drain their three replay slots. The
finite continuation reaches the requested group outcomes, a cleared review
gate and a durably readable issue result. The four-member witness starts and
ends without creating either optional protocol.
This is an existence guarantee under cooperative scheduling and delivery.

`UnifiedProgressPrefix` follows the unified transition history from a board
with no prior committed execution. It checks the goals of surviving members.
The [middle-removal witness](../formal/KanderFormal/Proofs/UnifiedWorkflowGap.lean)
removes task 2, retains IDs 1, 3 and 4, and proves durable issue publication
for tasks 1 and 4 after task 3 withdraws.

## Phase inputs

For a pending issue admission, the proof consumes the facts for the current
review phase, room for bounded counters, issue evidence and sourced user
inputs. It requires a writable control plane and a clear dispatch gate.
Historical done slots must already have residual records. A cancellation
still in intake requires its bound withdrawal authorization.

| Prefix | How the continuation reaches delivery |
| --- | --- |
| Joint schedule | Finish the remaining schedule from the recorded history, plan layout, outstanding withdrawals and observed member versions. |
| Joint rework | Run the admissible correction and dispatch operations, then close and seal. |
| Sealed | Apply the exact pending cycle rebind when needed. Prepare a roster against the resulting member window. |
| Delivery ready | Check published deliveries and frozen versions. Reserve inline or start a paged upload. |
| Paged upload | Append the remaining ordered pages, restore the request actor, refresh an expired ticket and check the reconstructed snapshot. |
| Joint delivery | Resume the actual board phase. A joint delivery cannot be in intake. |
| Single batch | Advance intake members, close review or resume an upload as needed. Transfer, receipt, race, replacement and wrap prefixes resume directly. |

The proof constructs these paths from [review inputs](../formal/KanderFormal/Proofs/UnifiedWorkflowProgressReview.lean)
and [single-batch facts](../formal/KanderFormal/Proofs/UnifiedWorkflowProgressSingle.lean).
The production refinement bridge uses the rework specialization.

## Confirmation and records

[MultiTakeoverProgress.lean](../formal/KanderFormal/Proofs/MultiTakeoverProgress.lean)
splits progress into a prefix that never newly finishes any member and a
suffix of completion steps. Each unfinished deliverable member at the split
has a standing claim and a receipt in the committed execution. Cancelled
members have no receipt. A normalized group with a standing coordinator and
an unchanged live reservation can continue in place. The reservation binds
the reference, roster, authority generation and containment observation.
`standing_at_ceiling_progress` proves completion with no spare target generation
when there is room for push intent and confirmation. A stale reservation
uses the ordinary takeover budget. Both cases exclude a cancelled member's
work already present in cumulative remote history.

[UnifiedWorkflowProgressBoard.lean](../formal/KanderFormal/Proofs/UnifiedWorkflowProgressBoard.lean)
projects the confirmed claims onto the corresponding residual slots in
goal-vector order. The invariant pairs every numeric task ID with its
canonical ledger key (`t` followed by the decimal ID). The completion
proof uses that exact key. The four-member witness records the first
task and proves the second still cannot finish. Exchanging two same-goal
ledger slots violates the invariant. [Holder recovery](../formal/KanderFormal/Proofs/ResidualProgressHolders.lean)
models a successful receipt delivery. The caller must match the unfinished
card and the dispatch round and epoch due for its phase. The dispatch kernel
still validates execution authority. A finished card receives no active
credential. These facts are derived in the continuation without requiring
holders or a pre-authorized oracle at the initial state.

[RecordedStep](../formal/KanderFormal/Proofs/ResidualProgressRecorded.lean)
tracks the constructive suffix. Its projection uses no human or Leader
triage. The record write precedes the atomic completion step, which
preserves the recorded flag through review-item appends. The proof derives
records for every delivered slot before lifting the remaining multi-takeover
completion steps. The ambient transition relation still permits later triage.

## Admitted issues

Once the issue is admitted, progress uses the current provider invariant.
It skips admission and board completion. The classification in
[IssueProviderProgress.lean](../formal/KanderFormal/Proofs/IssueProviderProgress.lean)
identifies unobservable pre-send post and close cuts, missing external
inputs, or an authorized client continuation. The success theorem requires
the first two classes to be absent and enough counter room for reconciliation.
The continuation preserves work and state versions. It does not synthesize
a new external comment, reopen, work version or user decision.
