# Distributed Issue results

Issue completion uses the imported anchor and its complete work set. The provider remains on the client. The service stores formal result history and serializes each update through an independent resource version. No result operation borrows a completed task's former claim or changes its card revision.

## Evidence and CAS

`POST /api/v1/projects/{project}/issues/results/view` takes `source_key` and the anchor `task_id`. The service resolves the confirmed imported repository and issue number itself, requires every remaining member to be complete, and returns the work evidence, result store and resource revision. A sibling query names the canonical anchor in its rejection.

`POST .../issues/results/save` binds that query, `expected_revision`, `work_digest`, and the complete typed store. The service rechecks the work set, original source binding, member versions, completion state and report evidence under one board-exclusive `project.sqlite` transaction. It writes the next result version and exact idempotency receipt in that same SQLite transaction. New members, changed documents, a stale result revision or removed history refuse the write. Read-only transaction views grant no card or control write capability.

The first central write adopts validated result history from a migrated v1 board. Earlier comment bodies, numeric identities and decisions remain intact. Subsequent writes cannot remove records, regress a published result or reuse a settled close decision. The issue index reads the central evidence version so all clients see whether a result is still pending.

## External effects

The existing result protocol performs semantic assessment on the client. It checks every criterion, recorded verification commands, delivery identities, full-resolution evidence, safe comment content and complete provider observations. The service does not run `gh` or independently verify GitHub facts.

Before posting a comment, the client saves its exact body, random marker, numeric actor identity and uncertain status through CAS. A competing save fails before calling the provider. Before closing, it separately saves explicit user consent for the current issue state version and an uncertain close intent. Publishing a result never implies permission to close.

Provider writes are attempted once. A response error does not prove no effect. Another client can reconcile an uncertain comment only through complete remote observations that match its exact body and numeric author; a temporarily absent comment does not permit another post. A closed observation can reconcile an uncertain close. Reopening invalidates earlier consent. Refusal persists until an explicit reconsideration for that same state. Unknown outcomes remain visible for inspection.

Private save receipts freeze the original request and idempotency key before transport. An already committed response can be recovered without repeating the domain write. These receipts do not claim exactly-once provider delivery.

## Client sessions

CLI result actions and the TUI result callback bind the protocol to the typed service. Inspection files live in the client project's private directory. They are not a writable board or an offline queue. The launcher uses the downloaded anchor's frozen language and document, rather than resolving a local card path.

A result start has a private action journal. It records session allocation, the task file and launch/prompt boundaries before their effects. A completed logical retry returns the existing session. An uncertain retry retains its evidence and refuses another launch. A lost prompt delivery preserves the terminal scene and task file. `kander issue result ... --operation-id <stable-id>` identifies an intentionally new session; a different ID does not settle an earlier uncertain effect. The launched session has its own execution identity and clears inherited task/coordinator authority.

The service does not manage the lifetime of a result session as a task lease. Concurrency at the external-write boundary is controlled by the durable uncertain intent and the result resource CAS. Task workers continue to renew their own working/review claims independently.

## Verifying provider observations

The `issueassessment` kernel checks the work-card outcome, proposal evidence and identity of a recovered comment. Inspection scans the complete listing in provider order. It accepts the first comment with a positive ID, the original author's ID and the exact saved body including its nonce. The POST reply uses the same guard. After any finite series of inspections without a match, the uncertain record still contains its original body and author. A later matching observation records its comment ID. See [the observation proofs](../formal/KanderFormal/Proofs/IssueProviderObservation.lean).

Two service histories illustrate the recovery boundary. The service can commit the intent and lose its response before the client calls the provider. The provider can also accept the POST, lose its response and temporarily return a listing without the comment. Retrying on the strength of that listing would duplicate the second publication. The [HTTP regression](../internal/server/issue_results_observation_test.go) reads both histories from a second client and counts the actual calls. The [command regression](../internal/server/issue_results_command_test.go) also reads the first close decision back after reopening and exercises a fresh refusal against the new state version.


[The close-decision proof](../formal/KanderFormal/Proofs/IssueDecisionProgress.lean) scans the complete ordered decision history for the observed state version and checks the request against the token of the current work and remote snapshot. A fresh authorized decision appends its state version, answer and user reference. Only the saved uncertain consent initiates a provider close. Any finite sequence of inspections preserves the original consents. An observation of closure settles an uncertain close. A new open state version supersedes an uncertain close from the prior version. Repeated observations of the same open version leave that consent uncertain. These statements assume successful durable saves and accurate observations and do not establish atomicity between the provider read and its close request.

[The composed progress proof](../formal/KanderFormal/Proofs/IssueProviderProgress.lean), [invariant proof](../formal/KanderFormal/Proofs/IssueProviderInvariant.lean), [joint coupling proof](../formal/KanderFormal/Proofs/IssueProviderJoint.lean), and [safety proof](../formal/KanderFormal/Proofs/IssueProviderSafety.lean) quantify over every reachable prefix from the real initial state across publication, equivalence (requiring a visible matching comment), definite rejection, reassessment, uncertain cuts (`beforePost`, `acceptedInvisible`, `beforeClose`), service restarts, CAS conflicts, evidence changes, and reopens. Every prefix is classified into an unobservable pre-send cut, a missing sourced external input (`MissingInput`, with converse impossibility theorems under `ClientStep`), or a finite `ClientStep` suffix (fixed `workVer` and `stateVer`, sourced `UserGrant`) reaching any of the five fixed authorized outcomes with independent `PersistedStore` read-back (`durableReadBack`) and monotonic consent and record history. The joint theorem (`IssueProviderJoint.joint_group_delivery_to_issue_outcome`) couples `WorkflowProgress` group delivery completion through `admitFromBoard` (per-member `GroupWorkEvidence`, `IssueWorkAdmission.ready`, `IssueAssessment.workAdmission`, `siblingInclusion`, and `report`, with negative controls `missing_anchor_report_blocks_admission` and `missing_sibling_report_blocks_admission`) to separate durable read-back of board completion and issue outcome.
