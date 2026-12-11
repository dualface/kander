# Unified Multi-Takeover Progress and Production Read-Write Refinement (Wave 4 Capstone)

This companion document details the Wave 4 capstone proofs (`20261211-formal-unified-multi-takeover-refinement-v2-task`) that unify every Wave 0–3 state machine and high-level progress/recovery proof into one top-level `UnifiedWorkflow` model, generalize multi-takeover progress to arbitrary finite rosters, and prove concrete 5-surface production read-write refinement backed by Go E2E, SQLite `taskindex`, route, and AST coverage gates. It closes residual `20261209-unified-workflow-progress-v2-task.002` against `v2`.

## 1. Generalized Arbitrary-Roster Multi-Takeover Progress (`MultiTakeover*`)

Prior to Wave 4, `WorkflowProgress` confined its handoff/takeover branch to a fixed 3-member `handoffRoster` (`[.deliver, .deliver, .cancel]`) and single-handoff `InFlightPush`. The five new Lean modules generalize this directly over all 9 production kernels (`ServerClaim`, `ServerGroupLease`, `ServerIntegration`, `ServerDelivery`, `CardLifecycle`, `ExecutionLedger`, `Dispatch`, `MemberDelivery`, `RosterAssembly`):

| Module | Role | Key definitions and theorems |
| --- | --- | --- |
| [MultiTakeoverModel.lean](../formal/KanderFormal/Proofs/MultiTakeoverModel.lean) | Arbitrary-roster state & transition model | `MultiState`, `MemberSlot`, `CoordState`, `TargetState`, `RemoteState`, `CommittedExec`, `MultiTakeoverStep` covering intake, review gate, arbitrary member `claim`/`takeover`/`republish`, arbitrary coordinator `acquire`/`expire`/`takeover` (`ServerGroupLease`), inline (`≤ 256`) and protocol-8 paged (`> 256`, `RosterAssembly`) reservation, arbitrary target `expire`/`takeover` (`ServerIntegration`), concurrent multi-push CAS (`RemoteState`), historical `committedExecs : Nat → Option CommittedExec`, wrap-up `Dispatch`, and `multiOutcomes`. |
| [MultiTakeoverSafety.lean](../formal/KanderFormal/Proofs/MultiTakeoverSafety.lean) | Global invariants & monotonicity | `MultiInv`, `multi_step_preserves_inv`, `multi_takeover_preserves_intent` (intent vector preservation + `.deliver` never borrows `.cancel`), `multi_takeover_cas_at_most_once` (`advances = if reviewed then 1 else 0`), `multi_takeover_committed_execs_monotone`, `multi_takeover_cancel_no_receipt`, `multi_takeover_single_active_authority`. |
| [MultiTakeoverProgress.lean](../formal/KanderFormal/Proofs/MultiTakeoverProgress.lean) | Universal reachable-prefix progress | `MultiTakeoverTCB`, `multi_takeover_reachable_progress`: from ANY reachable `MultiState` prefix over ANY finite non-empty roster (`≤ 256` inline or `> 256` protocol-8 paged upload), under explicit `MultiTakeoverTCB` (standing headroom + storage/Git/service liveness), constructs a finite suffix reaching `multiOutcomes = some goals`, preserving all historical `committedExecs`, and keeping `remote.advances ≤ 1`. |
| [MultiTakeoverWitnesses.lean](../formal/KanderFormal/Proofs/MultiTakeoverWitnesses.lean) | Concrete multi-takeover witnesses | `multi_takeover_four_member_witness` (4-member `[deliver, deliver, cancel, deliver]`, ≥ 2 member takeovers, ≥ 2 coordinator takeovers `1→2→3`, ≥ 2 target takeovers `1→2→3`, concurrent multi-push CAS `advances = 1`, historical `committedExecs 2` & `3` readable, `.cancel` zero receipt) and `multi_takeover_paged_257_witness` (257-member `> 256` protocol-8 paged upload multi-takeover verified in O(1) kernel time). |
| [MultiTakeoverRefusals.lean](../formal/KanderFormal/Proofs/MultiTakeoverRefusals.lean) | Direct negative controls & audit export | 10 direct `¬ MultiTakeoverStep` / refusal theorems (`refuse_preempt_active_member_claim`, `refuse_preempt_active_coord_lease`, `refuse_preempt_active_target_exec`, `refuse_stale_coord_confirm`, `refuse_stale_target_gen_confirm`, `refuse_stale_member_receipt_finish`, `refuse_stale_member_holder_republish`, `refuse_cancel_on_deliver_member`, `refuse_ceiling_exhausted_takeover`, `refuse_stale_upload_after_coord_takeover`) and `MultiTakeoverProgress.audited` (21 registered theorems). |

## 2. Top-Level Capstone Unification (`UnifiedWorkflowModel`, `UnifiedWorkflow`)

`UnifiedWorkflowModel` and `UnifiedWorkflow` compose EVERY Wave 0–3 high-level progress/recovery subsystem and all control-plane kernels into a single top-level transition relation `UnifiedStep cfg` without modifying `IssueProviderJoint.lean` or fabricating any `WorkflowProgress.Board` shortcut:

- **Composed subsystems in `UnifiedState`** ([UnifiedWorkflowModel.lean](../formal/KanderFormal/Proofs/UnifiedWorkflowModel.lean)):
  - `multiTakeover : MultiTakeoverModel.MultiState` (arbitrary-roster multi-takeover delivery)
  - `reviewFlow : JointReviewProgress.JointState` (multi-batch review + Wave 0 fix-dispatch acceptance/expiry + sealed reclaim)
  - `reviewPub : ReviewPublicationProgress.MultiPubState` (joint review publication handshake)
  - `preDispatch : Option PreExistingDispatchProgress.PreExistingJointState` (6-phase pre-existing bound dispatch cleanup + blocking proposals)
  - `dynStray : Option DynamicRosterStrayClosure.GroupStrayState` & `dynReopen : Option DynamicRosterReopen.ReopenedBoard` (dynamic `add_members`, `remove-member`, reopened groups, stray-coexistence closure)
  - `targetRewrite : Option (TargetRewriteModel.Sys Nat)` (client auto-merge & external target-rewrite recovery)
  - `residual : ResidualProgress.UnifiedState` (atomic residual completion gate & effective triage projection)
  - `startOrder : StartOrderWorkerProgress.JointState` & `workerReq : WorkerRequestProgress.JointState` (directed host start orders & worker request delivery/answer replay)
  - `control : ControlPlaneState` (CardManagement, ServerReceipt, ProjectPolicy, ProjectBinding, HostRegistry, IssueImport, BoardImport/ImportPublication, JournalMaintenanceRecovery, StartupLeaseRecovery, ArchivePrune, ReviewCompaction, ServerGCReceipt, ClientGCRemoval)
  - `issueSys : Option IssueProviderModel.Sys` (terminal issue result publication & authorized close)
- **Direct issue admission (`admitFromUnified`)**:
  - Defined directly on `unifiedOutcomes u` (requiring `reviewGateCleared = true`, `MultiTakeoverModel.multiOutcomes = some gs`, and matching `ResidualProgress.cardOutcomes`).
  - Excludes `.cancel` siblings via `IssueProviderJoint.deliveredSiblings`, checks `IssueWorkAdmission.ready`, `IssueAssessment.accepts "workAdmission"`, anchor `IssueAssessment.accepts "report"`, and per-delivered-sibling `IssueProviderJoint.allMembersAdmitted`.
  - `admitFromUnified_equiv_admitFromBoard` proves exact semantic equivalence with `IssueProviderJoint.admitFromBoard` on the single-batch slice without altering `IssueProviderJoint.lean`.
- **Top-level theorems** ([UnifiedWorkflow.lean](../formal/KanderFormal/Proofs/UnifiedWorkflow.lean), `UnifiedWorkflow.audited` = 16 registered theorems):
  - `unified_step_preserves_inv` and `unified_safety_invariants`
  - `unified_rework_residual_to_issue_outcome` and `unified_workflow_progress` (end-to-end convergence from start-order launch, worker request delivery, multi-batch review/rework, arbitrary-roster multi-takeover delivery, and atomic residual gate to durable committed issue publication)
  - `unified_rework_residual_takeover_to_issue_witness` (concrete non-empty 4-member witness across all subsystems with `coord.gen ≥ 3`, `target.gen ≥ 3`, historical `committedExecs 2` & `3`, `remote.advances = 1`, zero human residual triage before `done`, and `.cancel` sibling 3 excluded from `workSet`)
  - 7 direct cross-subsystem negative controls: `neg_missing_residual_blocks_done_and_issue`, `neg_unclosed_review_batch_blocks_delivery`, `neg_unaccepted_fix_dispatch_blocks_clear_and_delivery`, `neg_expired_fix_dispatch_blocks_clear_and_delivery`, `neg_stale_generation_blocks_unified_write_and_confirm`, `neg_missing_large_report_blocks_admitFromUnified`, and `neg_cross_group_evidence_blocks_admitFromUnified`.

## 3. Concrete 5-Surface Production Read-Write Refinement (`UnifiedWorkflowProdModel`, `UnifiedWorkflowRefinement`)

To discharge `WorkflowProgress.lift_terminal_path` across the actual v2 server architecture, [UnifiedWorkflowProdModel.lean](../formal/KanderFormal/Proofs/UnifiedWorkflowProdModel.lean) and [UnifiedWorkflowRefinement.lean](../formal/KanderFormal/Proofs/UnifiedWorkflowRefinement.lean) (`UnifiedWorkflowRefinement.audited` = 13 registered theorems) establish a concrete 5-surface production model and forward refinement:

- **Five production state surfaces (`ProdState`)**:
  1. `boardFiles : BoardFileSurface` (authoritative board/review/dispatch/residual/issue-result files + `compactionWarning` + `deferredResidualIDs`)
  2. `controlFiles : ControlFileSurface` (service claims, group leases, integrations, receipts, policy, binding, hosts, start orders, group `BranchSnapshot`)
  3. `taskIndex : TaskIndexSurface` (rebuildable SQLite `index.sqlite` projection + `rebuilding : Bool` fail-closed latch)
  4. `localJournals : LocalJournalSurface` (client journals, credentials, bounded shared `eventLogCursor` & `eventRetentionFloor`)
  5. `env : EnvSurface` (authoritative server clock `now` + external TCB realization)
- **Exhaustive entry inventories checked by `decide`**:
  - `ProdWriteEntry.all.length = 73`: all 63 non-GET business routes + all 10 background loops.
  - `ProdReadEntry.all.length = 43`: all 36 state-sensitive GET routes + all 5 read-only POST queries + embedded `server.TaskAccess` and `server.Subscribe`.
- **Refinement & read-view theorems**:
  - `lift_unified_terminal_path`: generalizes `WorkflowProgress.lift_terminal_path` to `UnifiedWorkflow` with concrete-to-abstract read-view consistency at every step.
  - `readView_agrees_with_project`: proves exact agreement between `readView p` and `abstractReadViews (project p) ...` covering `claimView` (resolving group `BranchSnapshot`) vs `visibleClaim` (`GET .../tasks` omitting `claimPending` and not inheriting group `BranchSnapshot`), `indexRebuilding=true` fail-closed refusal (`index_rebuilding`), `residuals` default hiding of `review-deferred` vs `include_deferred=true` / explicit `category=review-deferred`, shared `eventLog` reset cursor (`Reset: true`) + non-lagging `policyView`, historical `committedExecs` readback, and damaged compaction receipt non-masking (`CompactionError`).
  - `prod_step_refines_unified` & `prod_refused_preserves_readView`: every accepted `ProdStep` preserves `ProdWellFormed` and refines to stuttering or `UnifiedStep`; every refused `ProdRefused` leaves `p`, `project p`, and all 43 `readView` entries strictly unchanged.
  - `prod_refines_unified_terminal_path`: instantiates `lift_unified_terminal_path` on `ProdState`, leaving ONLY the 6 explicit external TCB classes + finite counter headroom.
  - 4 negative controls: `neg_stale_get_claim_gen_refused_then_fresh_accepted`, `neg_stale_get_target_gen_refused`, `neg_unflagged_stale_taskindex_violates_refinement`, and `neg_default_residual_list_hides_deferred_without_masking_gate`.

## 4. Explicit 6-Class External TCB Boundary (`ExternalTCBContract`)

Every remaining assumption outside the proved Lean 4 models (plus finite `uint64` counter headroom for `revision`, `generation`, `seq`, and `next` carried explicitly as subsystem preconditions) is isolated into the 6 explicit external TCB classes in `UnifiedWorkflowModel.ExternalTCBContract`:

1. **Lean 4 kernel and three standard axioms**: trust in the Lean 4 typechecker and `[propext, Classical.choice, Quot.sound]` (zero `sorry`, zero custom axioms, zero `native_decide`).
2. **Unverified code/test/vector generators (compensated by differential vectors)**: the Lean-to-Go/test/vector emitters are ordinary Lean programs compensated by exhaustive bounded differential vector testing and byte-for-byte freshness checks in `scripts/formal-check.sh`.
3. **OS / filesystem locks, atomic replacement, and hash primitives**: exclusive file/board locks, same-volume atomic rename/write, EOF append+sync, no-follow stat, SQLite ACID durability, and collision-resistant SHA-256 content hashes.
4. **Physical network, clock, and scheduler liveness**: eventual reachability of the Kander service, monotonic server clock fidelity, OS process/terminal probes, and fair retry/recovery scheduling.
5. **External Git CAS and GitHub issue-provider semantics**: Git ≥ 2.38 (`merge-tree`, ancestry, object identity), atomic remote CAS ref updates (`update-ref` / push CAS), and external issue-provider API comment/state visibility.
6. **Human and external reviewer decision supply**: explicit user withdrawal references, human/leader residual triage, issue-close consent decisions, and passing external review runs.

## 5. Production Go Refinement Tests & Automated Coverage Gates

- **SQLite `taskindex` refinement** ([internal/server/task_index_refinement_test.go](../internal/server/task_index_refinement_test.go)): differential checks against independent board file scans across all 5 exact filters + combinations, `< 3`-rune `LIKE` escaping (`%`, `_`, `\`), `≥ 3`-rune FTS5 trigram search (quotes, Unicode/CJK, case-insensitive ASCII), multi-page keyset cursor pagination and 5 cross-scope cursor refusals, embedded `server.TaskAccess`, controlled clock `ClaimLapsed` rendering, `indexRebuilding=true` fail-closed refusal (`CodeIndexRebuilding`) + recovery, and corrupt `index.sqlite` startup repair.
- **Multi-takeover E2E workflow** ([internal/server/multi_takeover_workflow_test.go](../internal/server/multi_takeover_workflow_test.go)):
  - `TestMultiTakeoverFourMemberUnifiedWorkflowToIssueResult`: 4-member roster (`[m0 anchor, m1 deliverable with open residual + pending agent proposal, m2 withdrawn .cancel, m3 deliverable]`), ≥ 2 member takeovers (`m1`, `m3`), multi-round PMQA rework → fix dispatch → disposition → advance → seal, ≥ 2 consecutive coordinator takeovers (`gen 1→2→3`), ≥ 2 target integration generations/takeovers (`gen 1` historical committed → `gen 2` mid-push lapse → `gen 3` confirmed, with both historical `gen 1` and latest `gen 3` executions readable), wrap-up with zero human residual triage before `done` → later human triage, terminal `IssueResult` admitting ONLY `[m0, m1, m3]` and excluding withdrawn `m2`, plus active/stale/withdrawn negative controls.
  - `TestMultiTakeoverPaged257RosterAcrossCoordinatorAndTargetTakeover`: 257-member (`> 256`) protocol-8 paged upload across coordinator takeover (`gen 1→2`) and mid-push target takeover (`gen 1→2`), preserving all 257 roster rows and stale-generation fencing.
- **Full 36 GET + 5 read-only POST + `server.Subscribe` read-write refinement** ([internal/server/workflow_read_write_refinement_test.go](../internal/server/workflow_read_write_refinement_test.go)): exercises all 36 state-sensitive GET routes, all 5 read-only POST queries, embedded `server.Subscribe` + aged cursor `Reset: true`, `claimView` vs `visibleClaim` group `BranchSnapshot`, 30s `ObservationTicket`, damaged compaction receipt non-masking (`CompactionError`), `review-deferred` filtering, wrap-up witness gating `evidence-cleanup`, refusal read-view preservation, and stale-GET fencing + fresh-GET recovery.
- **Automated coverage gates**:
  - [server/routes_test.go](../server/routes_test.go): dynamic 1-to-1 verification of both non-GET (`TestWorkflowEntryCoverageMatchesRoutes`) and GET (`TestWorkflowEntryCoverageMatchesGETRoutes`) tables in [workflow-entry-coverage.md](workflow-entry-coverage.md) against `server.Routes()`, plus relative link existence and retirement of closed open-gap placeholders (`TestWorkflowEntryCoverageLinksAndNoOpenGaps`).
  - [internal/server/workflow_coverage_gate_test.go](../internal/server/workflow_coverage_gate_test.go): `go/parser` + `go/ast` static 1-to-1 verification of all 8 multiplexed sub-action sites (`review_actions.go`, `dispatches.go`, `review_runtime.go`, `execution.go`, `integration.go`, `review_plan_extend.go`, `review_evidence.go`, `groups.go`) and all 10 background loops in `Execution outside HTTP`.
