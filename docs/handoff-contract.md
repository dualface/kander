# Linear Worktree Handoff Contract

Kander supports linear, shared-worktree task handoffs using a single user-facing metadata field (`HANDOFF_TO`), a non-terminal handoff column (`handed_off`), explicit start authorizations (`StartAuthorization`), and durable successor start intents (`SuccessorStartIntent`). There is no sequence ID, member table, sequence lease, or separate sequence coordinator.

## User Metadata and Role Derivation

A task card may declare at most one successor in its `spec.md` header:

```markdown
- HANDOFF_TO: 20261219-next-task
```

- `HANDOFF_TO` must be empty or a single canonical task ID in the same project. Lists, spaces, commas, cross-project prefixes, and self-references are rejected.
- Roles are derived purely from incoming and outgoing `HANDOFF_TO` edges:
  - `standalone`: no incoming edge and no outgoing edge
  - `head`: no incoming edge and one outgoing edge
  - `middle`: one incoming edge and one outgoing edge
  - `tail`: one incoming edge and no outgoing edge
- Legacy task groups (`TASK_GROUP != ""`) cannot participate in handoffs. Setting `HANDOFF_TO` on a grouped card, pointing `HANDOFF_TO` at a grouped card, or adding `TASK_GROUP` to a card with incoming/outgoing handoff edges is rejected.

## Graph, Dependency, and Prerequisite Rules

Before a handoff chain executes (and during `kander check`), the server validates the entire chain:

- **No self-loop, cycle, fork, or convergence**: Every node has at most one outgoing edge and at most one incoming edge, and walking edges must terminate at a unique `head` and unique `tail`.
- **Target existence**: Draft cards in `backlog` may reference a not-yet-created `HANDOFF_TO` target, but execution and `kander check` reject missing targets.
- **Uniform binding and integration target**: Every member of a chain must belong to the same project, share the same repository binding, and resolve to the same effective integration target (explicit `INTEGRATION_TARGET` or the project's default target branch).
- **No intra-chain `PREREQUISITES`**: No member of a handoff chain may list another member of the same chain in `PREREQUISITES`, even without creating a cycle.
- **Tail-only external dependencies**: External cards that depend on a handoff sequence in `PREREQUISITES` may reference only the `tail` card, never `head` or `middle`.
- **Merged wait-cycle detection**: Wait-cycle detection merges `PREREQUISITES` edges with `HANDOFF_TO` precedence edges so cross-mechanism cycles (`head -> tail` handoff, `ext` depends on `tail`, `head` depends on `ext`) are rejected.
- **Full-chain external prerequisites before head start**: Before `head` may be claimed or start-ordered, all external `PREREQUISITES` across every member of the chain must be satisfied (`done`, or `archived` with `RESULT: completed`). Prerequisites with published deliveries must be attested as contained in the start baseline (`PrerequisiteAttestation` carrying `base_commit`, frozen onto the chain's `head_base_commit` at head claim); no-delivery prerequisites follow completion evidence.

## Pre-Execution Chain Freeze

When `head` is claimed, the server atomically freezes a `HandoffChainFreeze` record in `project.sqlite` for every member of the chain, recording:

- Chain member order, `head` and `tail` identities, and each member's role, incoming edge, and outgoing edge
- Project binding fact (`project_id`, `remote`, `mode`, `binding_revision`) and effective `integration_target` / `branch_mode`
- Once handoff begins, `head_base_commit` and `worktree_id`

While frozen:

- Mutating `HANDOFF_TO`, `INTEGRATION_TARGET`, or `TASK_GROUP` on any chain member is rejected. Adding or changing `HANDOFF_TO` on an already-started card (outside `backlog`/`todo`) is also rejected, and `POST .../handoff` requires a chain frozen at head claim.
- Once frozen, every subsequent validation and gate uses the frozen `integration_target` and `branch_mode` rather than recomputing from live policy defaults.
- Adding an incoming `HANDOFF_TO` edge from an external card to a frozen `head` (or any already-started card) is rejected; concurrent incoming-edge writes serialize with `head` claim under the board lock.
- Takeover and reclaim of a frozen handoff card verify chain integrity and restrict recovery to the origin host.
- Repository rebinding (`POST /api/v1/projects/{project}/binding`) is blocked while any card is in `handed_off` or belongs to an unfinished frozen chain.

## Immutable Handoff Record and Origin-Host Stop-Write Confirmation

- Non-tail cards (`head` and `middle`) cannot move to `review` or `done` and cannot enter `handed_off` through `POST .../move`.
- `POST /api/v1/projects/{project}/tasks/{task}/handoff` atomically:
  1. Verifies the standing holder claim, generation, origin host client ID, frozen chain, and `todo` successor state.
  2. Moves the predecessor `working -> handed_off`, releases its claim (fencing all further old-generation writes and renewals), and supersedes its open start orders.
  3. Persists an immutable `HandoffRecord` binding `project_id`, `from_task_id`, `to_task_id`, `from_execution_id`, `from_generation`, `host_client_id`, `head_base_commit`, `handoff_commit`, and `worktree_id`.
  4. Replays identically if the same holder repeats the exact handoff core; rejects conflicting payloads with `handoff_conflict`.
  5. If an active contract-matching `StartAuthorization` already covers the successor, atomically stages a durable `SuccessorStartIntent`.
- `handed_off` is **not** final delivery:
  - It cannot satisfy `PREREQUISITES` or trigger issue completion on its own. The tail's confirmed outcome can later satisfy an issue linked to this member. The handoff never triggers automatic archival or pruning. Evidence cleanup stays blocked until dismissal.
  - Only `handed_off -> archived | trash` is permitted after handoff; returning to `working`, `todo`, `review`, or `done` is rejected.
  - If a successor is missing, cancelled, or trashed, the predecessor remains preserved in `handed_off`, pending/ordered intents and bound start orders are cancelled, and the predecessor is never auto-promoted to `tail`.
- **Origin-host stop-write confirmation** (`POST /api/v1/projects/{project}/tasks/{task}/handoff/stop-write`) is a separate server-clocked step:
  - For contract-only claims, `POST .../handoff` releases the predecessor's task write claim and issues a dedicated, stop-write-only HMAC proof token (`stop_write_token`, persisted locally outside claim credentials via `internal/remote/handoff_proof.go` so worker released-claim cleanup never erases it and it can never authorize task writes).
  - For contract-only claims confirmation requires authenticated origin-host credentials (`Kander-Client-Id == record.HostClientID` plus either `Kander-Handoff-Stop-Write-Token` or the predecessor's HMAC-derived `Kander-Claim-Token` and `Kander-Claim-Generation`) matching `(to_task_id, from_generation, worktree_id, handoff_commit)`.
  - Confirmation carries a bounded server-clock TTL (default 5 minutes, maximum 30 minutes) and can be refreshed across host restarts. Contract-only claims use the dedicated token. Shared execution requires a fresh [host signature](#first-claim-and-attachment).
- **Uniform successor claim and recovery gate**: Every claim, start-order, and recovery entry (`POST .../claim`, `POST .../start-orders`, `POST .../takeover`, `POST .../reclaim`) verifies:
  - The predecessor is in `handed_off` with a matching `HandoffRecord` (no skipping predecessors) and matching frozen `worktree_id` / `head_base_commit`.
  - Baseline delivery registration (`purpose: "baseline"`) binds and validates `head_base_commit` (for head) and predecessor `handoff_commit` (for successors) against the frozen chain so startup, baseline registration, and handoff commit consume one commit.
  - An origin-host `StopWrite` confirmation exists, matches the handoff record, and has not expired (`stop_write_required` / `stop_write_expired`), including on `takeover` and `reclaim`.
  - The target host matches `record.HostClientID` (`held_by_other`).
  - Successor claims inherit the frozen chain's `BranchSnapshot` rather than recomputing from live project policy after a policy switch.
  - Optional `handoff_check` fields match server evidence (`handoff_conflict`).
  - Automatic `StartOrder` creation resolves non-empty authorization constraints (`agent`, `launcher`) against the target host's advertised capabilities and persists them on the order; explicit manual `StartOrder` requests never inherit existing `authorization_id` or `intent_dedupe_key`.
  - Claims bound to a `StartOrder` inherit the order's `start_mode`, `authorization_id`, `intent_dedupe_key`, `handoff_check`, and execution target, validate actual `owner` and `launcher` against both the order and `StartAuthorization` (failing closed when a constrained field is omitted), and re-verify live host `order_protocol >= 5` for shared tasks on order accept, failure reporting, and bound claim (while keeping user order cancellation available).

## Explicit Start Authorization and Durable Successor Start Intent

- **`StartAuthorization`** (`POST /api/v1/projects/{project}/start-authorizations`, `GET .../start-authorizations`, `POST .../start-authorizations/{authorization}/revoke`):
  - Explicitly authorizes automated starts (`start_mode: "auto_advance"`). Card creation, drafts (`backlog`), dependencies, handoff commits, and prerequisite satisfaction never self-generate authorization.
  - Binds `project_id`, `scope` (`single_card`, `handoff_chain`, `task_set`), `source` (`user`, `leader`), mandatory `decision_ref`, optional execution constraints (`target_host`, `target_client_id`, `agent`, `launcher`), policy revision, and per-card `(task_id, contract_digest, integration_target, role, incoming_task_id, outgoing_task_id)`. Adding an incoming handoff edge after authorization changes the derived role/edges and invalidates the authorization with `contract_drift`.
  - `ContractDigest` hashes the frozen contract fields with acceptance criterion ticks normalized (`- [x]` / `- [X]` -> `- [ ]`), so controlled updates during execution (`IMPLEMENTATION`, `SUMMARY`, ticking acceptance criteria, `OWNER`, `SESSION`, `WINDOW`, `REVIEWS`, `DECISIONS`) preserve validity while contract changes trigger `contract_drift`.
  - Revocation atomically marks the authorization `revoked`, cancels bound `pending`/`ordered` `SuccessorStartIntent` records, and cancels bound open `StartOrder` records.
- **`SuccessorStartIntent`** (`GET /api/v1/projects/{project}/handoff-intents`, `POST /api/v1/projects/{project}/handoff-intents`):
  - Uses deterministic `dedupe_key = HandoffIntentDedupeKey(project_id, from_task_id, from_generation, to_task_id)` stored in `project.sqlite`, ensuring replay and server restart recovery never duplicate intents.
  - Grants **no** worktree write authority on its own; starting the successor still requires unexpired origin-host stop-write confirmation and an active, non-drifted `StartAuthorization`.
  - Order failure, cancellation, expiry, host loss, and launch rollback atomically settle the bound intent back to `pending` (when the chain and authorization remain valid) or `cancelled`/`blocked` under the same `dedupe_key`.

## Authorized scheduling

Use protocol 15 and a host advertising order protocol 5 for both manual and scheduled handoff orders. Protocol 14 still supports ordinary schedules. Protocol 13 authorizations remain passive. Opening a session, subscribing, creating a task, manually starting a card or satisfying a dependency grants no scheduling authority.

### Grant and inspect

1. Read each task and its handoff view. Show the operator the complete set of unstarted cards, all ordinary dependency edges, every consecutive handoff, each integration target, the repository, host name, client ID, policy, executor choices and launcher. A pair of ready tasks without an ordering edge can run in parallel. Include the entire unstarted suffix of each shared chain. Name external dependencies as prerequisites only. Omit them from the grant unless the operator also approved starting them.
2. Call `Project.CreateStartAuthorization(ctx, key, request)` on the public Go client, or POST to `/api/v1/projects/{project}/start-authorizations`. Set `schedule` to true, choose `single_card`, `handoff_chain` or `task_set`, and supply `source`, `granted_by`, `decision_ref`, `target_host`, `target_client_id`, `policy_epoch` and `policy_revision`. Copy the reviewed `TaskHandoffView.Repository` into `expected_repository` with its project ID, remote, mode and binding revision. A missing binding or any rebind since review, including a change back to the same remote, requires a fresh review of the grant. An unset project policy has an empty epoch and revision zero. Each `api.AuthorizedCardBinding` carries `task_id`, `expected_revision`, `contract_digest` from `api.StartContractDigest(task.Text)`, `integration_target`, `role`, the incoming and outgoing IDs where present, and `prerequisites` in expanded dependency order. Reuse the request key and body after a lost reply. Read current status separately.
3. The service checks the whole set under the project lock. It rechecks task move and claim authorization hooks, card review requirements, the decision mode, request confirmations, pins, bindings and the dependency graph. A request must already have passed submitter confirmation. Assignee decisions require the named assignee as user. Eligible backlog promotions, authorization, per-task state, receipts and events commit together. A failed batch promotes nothing. Each post-promotion revision is fixed. Revoke an overlapping authorization before granting another.
4. Call `Project.StartAuthorizations(ctx, taskID, status)` or GET the collection with optional `task` and `status` filters. Inspect `schedule[taskID]` for the current state, reason, attempt, revision, order and execution identity, retry time and update time. Use `start_authorization.scheduled_start_changed` as a refresh hint. Read the collection again on reconnect. The event stream is optional.

For a join of A and B into C, grant three standalone bindings with C's prerequisites set to A and B. For two independent pairs A to B and C to D, grant both head/tail pairs as a task set with reciprocal outgoing and incoming IDs inside each pair. The expected counts are three and four distinct launches respectively. See `TestScheduleConcurrentOrdinaryJoin` and `TestScheduleConcurrentSharedChains` in `internal/launch` for executable examples.

### Host checks and recovery

| State | Meaning and action |
| --- | --- |
| `waiting` | Check the prerequisite, handoff or host named by the reason. Restore the registered host and capabilities if it is offline or too old. |
| `ready` | The bound host receives a check in its heartbeat. It verifies the registration, repository and actual Git target. The server never runs Git. |
| `starting` | Inspect the order, generation and execution ID. For `launch_unconfirmed`, reconcile that exact local launch receipt or shared journal. Preserve the checkout and credentials while evidence is incomplete. |
| `confirmed` | The order reached started. Completion still requires the card's own delivery or handoff. |
| `retry` | A host check failed, an unclaimed order failed or expired, or the ordinary launcher proved rollback to the unchanged contract. Restore the host or target. The next sweep after the retry time can offer another check. |
| `blocked` | Inspect the rejection, cancellation, manual claim or changed contract. Resolve any prior execution first. Revoke and explicitly authorize a fresh snapshot when appropriate. The scheduler cannot provide a missing decision. |

The server reconciles from durable project facts after a move or handoff and on the order sweep, including after a restart. Ordinary prerequisites require a confirmed integration or an accepted no-delivery record. The service checks the same generation-specific receipts, closed review exemptions and cumulative tail decisions as the task integration endpoint. A historical completion with no such evidence blocks with `dependency_evidence_unknown`. Verify the original delivery and resolve that evidence gap before granting a new schedule. A worker verifies Git containment before ordering and again at launch. An intermediate handoff never satisfies an external dependency. A check failure is reported to `POST .../start-authorizations/{authorization}/check-failure` with `task_id`, `attempt` and `code`. Only the bound client and current ready attempt can consume it. The delays before attempts two through five are 5, 10, 20 and 40 seconds. An unknown launch outcome cannot issue a fresh generation.

A host runs up to eight concurrent prechecks and four concurrent starts. A check produces an ordinary durable start order with `schedule_attempt` and `authorization_id`. The project transaction admits one open order per task. An accepted order binds to a generation in the claim transaction. The host rereads the order before running the registered launcher. Ordinary automatic starts require a container launcher. If the start process exits and its order is still accepted and bound, the worker schedules a reconciliation after five seconds. It checks the original order, client, task, generation and execution against the locked launch receipt. If transport fails during reconciliation, the delay doubles up to one minute. Further replay requires a matching local receipt that still proves the command was never sent. Each replay uses the original claim key. Only a proven unlaunched execution can roll back. Missing or ambiguous evidence preserves the bound order. An omitted agent uses the usual card pin and difficulty resolution. Shared orders always use the Linux foreground supervisor with an exclusive head lock. Leave the launcher unset for a mixed grant.

Provision the shared driver's raw 32-byte Ed25519 seed as a private regular file outside both the checkout and the client home. The path is `<os.UserConfigDir()>/kander/handoff-hosts/<digest>.seed`, where the lowercase SHA-256 hex digest covers the canonical server URL, project ID and client ID separated by single NUL bytes. Provision the matching server public key as described below. The driver uses the noninteractive start variants of the embedded Codex and Claude definitions. Custom definitions must supply a foreground command that accepts the prompt without a terminal and exits after the stage. The driver may retry setup twice on the same bound order when its journal proves no writer attempt. A non-tail writer leaves a clean commit and writes JSON with nonempty `acceptance`, `known_issues` and `interfaces` strings at `KANDER_HANDOFF_STAGE`. After successful exit and verified drain the driver signs the stage, attempt, order, execution, HEAD and successor and saves the pending submission in the private project directory under `scheduled-handoffs/` before contacting the service. The original worker scans these records on startup and each host rescan. Up to four submissions can be retried concurrently. The writer lock, signed drain receipt and matching shared journal guard submission and replay. A confirmed matching handoff clears the pending record. A raw stage file alone cannot trigger recovery. The original host confirms stop-write, directory identity, branch and exact HEAD before a successor can claim. Use the existing shared recovery procedures below if the writer or driver stops early.

Use `Project.RevokeStartAuthorization` with a reason to withdraw the grant. Revocation and claim serialize under the same project lock. Revocation first cancels unbound orders and prevents later claims. A claim that committed first retains its owner and can confirm. Revocation never kills a writer. Preserve all journals and evidence on downgrade and drain or revoke schedules before returning to an older service.

## Protocol Compatibility and Error Codes

- **Client protocol**. Protocol 13 introduced handoffs. The transitional server requires protocol 15 for task reads, writes, cleanup and views containing handoff participants, including writes that introduce `HANDOFF_TO`. Older clients remain compatible with standalone and legacy group tasks until [group retirement](group-retirement.md). Sealing raises the server minimum to 16 for every domain request. Incompatible clients receive HTTP 412 (`protocol_incompatible`).
- **Worker start-order protocol**. Shared orders require client protocol 15 and worker order protocol 5 at creation, heartbeat delivery, acceptance and bound claim. Incompatible workers receive no shared orders or readiness checks. The server rechecks compatibility before replaying an acceptance. Standalone orders keep their existing requirements, including order protocol 3 for passive authorizations and 4 for schedules.
- **Stable error codes**: `handoff_invalid`, `handoff_conflict`, `stop_write_required`, `stop_write_expired`, `authorization_required`, `authorization_revoked`, `contract_drift`.
- **Canonical events**: `handoff.recorded`, `handoff.stop_write_confirmed`, `handoff.intent_changed`, `handoff.finish_changed`, `start_authorization.created`, `start_authorization.revoked`.

## Host execution and recovery

The shared runtime uses the protocol 13 claim and writer checks. Use the protocol 15 scheduled driver from the CLI, TUI or Web UI. Direct start, manual claim and ordinary resume refuse these cards.

### First claim and attachment

An operator provisions a separate Ed25519 key pair per server, project and client. The server reads the raw 32-byte public key from `<data>/handoff-hosts/<project-id>/<lowercase-hex-sha256-of-client-id>.pub` using `handoffproof.PublicKeyPath`. Only the operator can provision this directory. Missing pins, symlinks and mismatched keys block shared operations. There is no REST enrollment. Provision a rebuild host separately before manual recovery.

The trusted host calls `remote.NewSharedHost(session, privateKey)` with the corresponding private key from outside the checkout, client home and executor environment. It must retain access to this key across restarts. The key stays in the driver and supervisor processes. Their private socket closes on executor launch in the child. No claim or handoff response supplies a shared signing key. The supervisor signs a local drain receipt. The driver verifies it before signing a submission or confirmation.

`internal/handoffproof` signs the operation, project, client, task, execution, generation, request key and typed JSON payload under the domain `kander.shared-worktree.v1`. A claim uses generation zero before allocation and carries its signature in `shared_host_proof`, omitted from the signed payload. Commit and confirmation signatures use the allocated generation and travel in `Kander-Handoff-Stop-Write-Token`. The server verifies the pinned host signature before receipt replay. Commit also requires the live task credential. A confirmation refresh uses a new request key and requires the host to repeat the local checks.

The host calls `SharedHost.ClaimSharedWorktree` with a bound checkout, the task ID and a `SharedStart`. Manual runs and managed foreground agents follow the same checks. An automated start also supplies the explicit authorization ID and, for a successor, binds the stored intent. A manual run can omit authorization. Neither a dependency nor the presence of a handoff record authorizes automation.

The head claim supplies a fresh `shared_worktree_id`, an inspected revision and the prerequisite attestation for the whole chain. The server stores `worktree_generation` and `worktree_client_id` with the frozen head base and worktree ID. Each task view exposes the binding as `shared_worktree_id`. Only the head creates `<main>/worktrees/<head>/g<head-generation>` and `kander-task/<project>/<head>/g<head-generation>` during normal operation. A successor keeps its own task ID, execution ID, generation, lease, credential, baseline and evidence refs. Its baseline must equal the predecessor's handoff commit. Workspace updates must name the head branch. Ordinary tasks retain the per-generation branch rule.

The host takes a nonblocking exclusive file lock per project and head for each operation. Its private `shared-worktrees/<head>/<task>.json` journal records the request and replay key before claiming. It stores the main and linked directory identities, expected path, branch, base, tip, attempt and pending stage. The worker renews the execution lease, leaves process management to the supervisor and retains the session and window when removing a released credential.

### Exclusive writing

`RunSharedWriter` accepts an absolute foreground invocation and the previous attempt ID. The first attempt uses an empty ID. The host rechecks the current generation and renews the lease, records `writing` before spawning, and holds the lock through launch confirmation and process exit. Each Linux invocation runs under its own child subreaper in a private re-execution of the host binary. A private socket carries invocation and completion results. The supervisor waits for its direct child and reaps descendants, including orphaned processes in other sessions. If the driver exits, the supervisor cancels the direct child and waits without a deadline for all remaining descendants. Only an empty child set permits a durable `drained` record. Before replying, the supervisor independently writes `<task>.drain.json` with a signature covering the project, host, task, execution, generation, worktree, attempt and observed HEAD. After host process death, a new driver under the same lock can reconcile a `writing` journal only against a matching receipt. It checks the receipt again on every later use. A launch that never started restores the prior attempt. An ambiguous supervisor exit leaves the journal at `writing` and blocks further launches.

This guarantee assumes a trusted host OS, a single protected client home and an executor contained in the supervised process tree. A terminal multiplexer, an existing agent daemon or a service that can write outside that tree is not a supported writer. The caller must supply the actual foreground executor. The host has no mechanism to fence arbitrary processes of the same OS user. Idle observations, process names, released credentials and `guard-write` decisions cannot establish exclusive access. Other operating systems refuse shared execution until equivalent supervision exists.

### Transfer and restart

1. The predecessor's host driver calls `SubmitHandoff` after its writer drains. It checks the registered checkout, repository binding, directory identities, linked Git metadata, branch, exact HEAD, Git operation markers, tracked changes and untracked files. It refuses hidden index changes and locked worktrees. It saves the verified drain signature separately from the claim, records the acceptance result, known issues and successor interfaces in `stage` and publishes the exact commit to the task's generation evidence ref.
2. The server requires a confirmed launch, matching host and branch, and publication evidence for the current execution and card revision. One transaction stores the immutable record, releases the predecessor and creates any authorized pending intent. The predecessor can exit without acquiring successor credentials.
3. The original host calls `ConfirmSharedStop` for the designated successor. It rechecks the journal, stop proof, Git state and published ref against the committed record. It can refresh the confirmation after the original execution credential has been removed. The successor repeats local checks before claiming and attaching. The server checks the released predecessors, fresh execution identity and live confirmation under the claim transaction.
4. After a restart, `InspectSharedWorktree` reports the recorded execution, phase, last attempt, tip and pending stage. `RecoverHandoff` replays a pending submission or reads the matching committed result. `RecoverSharedWorktree` needs the recorded execution ID. It reconciles an uncertain claim or workspace update and verifies the live owner before returning an attachment. After a refused claim replay the driver marks the request refused only if a fresh read still shows `todo`. If the server may already have granted the claim, the driver keeps the original execution and request key for retry once the host pin is available again. A crashed foreground process may be retried with the last drained attempt ID. This same-execution retry preserves ordinary staged, unstaged and untracked changes while checking directory identity, branch, recorded HEAD, unresolved entries and Git operation markers. First launch, submission and cross-task attachment still require a clean checkout. Recovery never launches a process on its own.

Generic rollback, release, adoption, takeover, reclaim and dismissal cannot transfer or remove a shared scene. Local and server cleanup retain shared worktrees, branches, session records and evidence during handoff. Missing proof, dirty files or an unconfirmed drain require investigation. The runtime performs no reset, stash or cleanup to force progress.

### Lost origin host

A manual `rebuild` request can attach an unclaimed designated successor to a different client only for an origin-bound repository. It must carry `previous_client_id`, an explicit operator `decision` and evidence of prior host `isolation`. The trusted operator is responsible for isolating the old writer. The host checks the exact published commit and a vacant destination. The service records the recovery request and changes the frozen host in the same transaction as the claim. Local bindings, automatic starts and start orders cannot use this exception. The previous checkout remains intact. Only published contents can be reconstructed.

## Formal Verification and Downstream Integration

The core handoff invariants are formalized and proved in [HandoffContract](../formal/KanderFormal/Machines/HandoffContract.lean) and [HandoffContract proofs](../formal/KanderFormal/Proofs/HandoffContract.lean), with generated Go kernel `internal/statemachine/handoffcontract/zz_generated.go`, and integrated into the unified production route model ([workflow-entry-coverage.md](workflow-entry-coverage.md)). Ordinary CLI/TUI `start` and manual `claim` refuse handoff cards until the user-facing launch flow is enabled. The [client worktree model](formal-verification-worker-client.md#client-worktree-continuation-cleanup-rebind-and-delivery) covers the host-side transitions.

## Cumulative tail delivery

Use the current client, server and host together. A contract-only claim or old shared fixture without the required frozen evidence cannot authorize completion. Ordinary cards and legacy groups keep their own paths.

### Review scope and evidence

The head claim freezes each contract digest, threat model digest and the largest card size. The frozen head baseline O remains the review base even when the tail starts at a later handoff H. Every stage must descend from its own starting commit. The supervisor publishes a baseline at O and delivery evidence for any other tip. A tail starting at H can promote that exact SHA to a delivery in its own generation. The service retains the original baseline separately.

The tail task exposes `handoff_base` and `handoff_review_size`. Read `review` from the active tail's `GET .../tasks/{task}/handoff` response. Its ordered `cards` contain the frozen fields and their digests, threat models and predecessor stage records. Resolve outstanding items directly on the tail. Write `handoff/<full-HEAD-SHA>.json` on the tail with the current revision. Use the following shape, repeating the assessment once for **every** card, including the tail, in chain order.

```json
{
  "commit": "<full-HEAD-SHA>",
  "cards": [
    {
      "task_id": "<member-id>",
      "digest": "<digest-from-review>",
      "criteria": [{"passed": true, "evidence": "The regression test passed"}],
      "verification": "Commands run and results",
      "risks": "Remaining risks or none"
    }
  ]
}
```

Each checkbox requires one result in contract order. An unsuccessful assessment is a draft. After retesting, record the original failures and their resolution in the verification evidence and replace the draft. A passing assessment is immutable. Formal review requires every criterion to pass. The service verifies each selected run’s frozen assessment against the assessment for its reviewed commit before delivery and completion. A changed commit needs fresh results. To carry a conclusion through a mechanical correction, supply the same ordered assessments under the new commit ID. The service compares every criterion, risk and verification record before closing the batch and again at delivery. A change in those fields requires incremental review while the batch is open. When roles pass at different commits, the final assessment must match a selected independent review in that batch. Keep verification text free of secrets as it also supplies issue evidence.

Create a tail-only review plan starting at O. Apply role policy to the whole change and largest card. The reviewer receives the same frozen task context across runs. The current assessment accompanies the review context and incremental finding ledger. The server checks both originals. The tail executor handles repairs and sends the updated commit to independent reviewers through the existing advance and incremental review flow. A legitimate all-role exemption still requires a closed plan and delivery when HEAD differs from O. An unchanged chain uses O for both ends and a clean observed HEAD at O. The service refuses `N/A` targets and a shortened first range.

### Host integration and confirmation

After the writer drains, call `launch.DeliverShared` for a changed chain. The driver holds the shared lock, checks the active execution, branch, clean checkout, published predecessor refs and actual ancestry from O through each H to HEAD. Only the tail contributes to the integration. The server verifies its host signatures, frozen target, current generation, released predecessor evidence, closed review and results. Neither patch equivalence nor an extra empty commit is needed. The target must contain the reviewed commit.

Pass a `remote.VerifyCandidate` function that tests the supplied candidate SHA in isolation and returns nonblank verification evidence. The directory argument identifies the repository, whose shared worktree stays at the reviewed HEAD. A changed target, merged candidate or manual conflict resolution requires verification before integration. Supply a published merge as the optional via commit after resolving a conflict. Repeat with the same decision and via commit to resume the journal or synchronize a previously integrated result.

Call `SharedHost.CompleteTail` after recording the tail's summary or report and residuals. It checks actual target containment and local synchronization again, requiring renewed verification for subsequent target movement. Only a chain with O equal to every H and HEAD may omit integration. The service then requires a signed clean checkout confirmation, matching baseline evidence, a sealed review plan closed at O, and no non-baseline publication anywhere on the chain. A required role must supply its passing conclusion at O. An exempt batch still needs its no-delivery marker and observed HEAD at O.

The service writes `completion` and the tail's completed state in one project transaction. The record binds the frozen review, assessments, execution, generation, plan and closure digest, signed confirmation and integration execution when applicable. A retry after a lost reply can read the same receipt through any member's handoff view. Predecessors remain in `handed_off`. Task and list responses expose `handoff_outcome` as `pending`, `terminated`, `delivered` or `no_delivery`. External prerequisites name the tail. Issue progress and results can credit a linked predecessor only on confirmed completion. The initial receipt keeps cleanup ineligible until predecessor checks succeed. See [Scheduled execution and reports](#scheduled-execution-and-reports).

## Scheduled execution and reports

Use a registered Linux host with the seed and server pin described under [host checks and recovery](#host-checks-and-recovery). Create a successor before adding its ID as the predecessor's sole `HANDOFF_TO` value. The last card has no outgoing edge. A separate delivery uses `PREREQUISITES`. A join names each contributing tail. The integration target stays the same throughout a chain.

For example, the following plan includes a chain from `parser` through `adapter` to `integration` and one independent `docs` card. It assumes these cards already exist and passed intake. Leave the launcher unset to combine container-based ordinary starts and supervised shared writers.

```sh
kander start plan 20261219-parser-task 20261219-adapter-task 20261219-integration-task 20261219-docs-task
kander start authorize --confirm "$digest" --by alice --source user --decision "$decision" 20261219-parser-task 20261219-adapter-task 20261219-integration-task 20261219-docs-task
kander start status 20261219-adapter-task --json
kander start report 20261219-integration-task
```

Read `digest` and `parallel` from the JSON preview. The latter groups stages by dependency depth within the requested set. Actual starts still depend on host availability and external gates. Supply a decision reference covering the displayed targets and start scope. The server rechecks the binding and contracts atomically. Closing the initiating session leaves the grant in effect. Use `kander start revoke <authorization-id> --reason TEXT` to withdraw unclaimed starts. A later grant needs its own fresh preview.

TUI and Web start on a shared card preview the remaining unstarted chain on this host. Confirming binds that digest and the interactive decision maker. A stale preview, an old client without confirmation, and an invalid host cannot fall back to direct shared launch. Ordinary direct start keeps its existing behavior. The optional `flow` object on show and list and the `flows` snapshot map give the role, neighbors, host and grant status, scheduled attempt and reason, outcome, cleanup and action. The `handed_off` column is visible when occupied. The tail's detail shows the report even when cleanup remains unresolved.

The supervised host binds each successful writer exit to a signed local operation with the order, grant, execution, generation, attempt and tip. A stage passes its three evidence fields through `KANDER_HANDOFF_STAGE`. The tail uses `KANDER_HANDOFF_TAIL` and the cumulative review above. A changed chain goes through delivery, an unchanged chain through the no-delivery checks. The completion transaction creates the pending report, including a frozen narrative in the tail language and per-stage results. Completion releases the writing claim. The separate `POST /api/v1/projects/{project}/tasks/{task}/handoff/finish` uses host signatures and the completion proof to update progress by revision. A live scheduled execution can report a blocked writer through this route but cannot confirm cleanup. Each finish change emits `handoff.finish_changed` for every member. One distinct outbox batch carries the chain. The event and subscription flow include a localized `summary` with the target, delivery result, dismissal count, cleanup status and elapsed time, plus `report_command`. The text event stream displays both. The full report preserves residuals from each member of the frozen chain with their source task IDs.

The report uses the tail's `LANGUAGE`, including its own summary or `report.md`. Generated sections support English, Chinese, Japanese, Korean and German. For another language the executor provides translated labels in `report_labels` in the cumulative results, as listed in `rules/snippets/scheduled-execution.md`. These labels participate in the reviewed evidence digest. Before a passing assessment can be frozen the service lists any missing translations and rejects the incomplete submission. Delivery rechecks already closed batches against the archived review context and result digests without retroactively requiring translations. A missing translation on a legacy record leaves the stable key visible.

Only the original host can reconcile released predecessors. It checks every predecessor in the frozen review against its signed process-tree exit, retained execution, card, session and worktree. Supervised foreground writers have already exited before the next writer starts. Dismissal records this observation in the existing local journal without typing an exit command. A manual writer without an independent session is recorded separately. Foreign, stale, duplicated or unverified identities leave cleanup pending. No external prerequisite, planner, current session or other chain is a target.

After all dismissals are safe, cleanup checks the original head's intent, directory identities, branch and tip under the same writer lock. Dirty, untracked and ignored files prevent removal. Worktree removal uses Git without force, branch deletion compares the expected tip, and Git evidence cleanup covers only the verified member generations and the recorded integration source. Completion never authorizes deletion by directory naming alone.

Run `kander start status <task-id>` to inspect failures. On the original host use `kander start recover <task-id>` to reconcile a submitted stage, deliver a successfully drained tail or resume post-completion cleanup. The worker uses the same registered project scan and PATH selection as the launch driver, dropping order and execution identities for recovery. It reconciles signed stage submissions, resumes verified tail delivery after driver interruption and retries post-completion cleanup. A per-tail lock serializes delivery attempts. A changed candidate requiring evidence suspends worker delivery with `candidate_verification_required:<SHA>` until verified. If the writer failed, inspect its files and use `--retry-attempt` with the reported drained attempt to retry the same working execution under the existing grant. Missing proof of shutdown blocks further writing. For a changed integration candidate, verify the exact SHA independently and provide `--candidate SHA --verification TEXT`, adding `--via SHA` for a published resolution. After completion, retries only reconcile dismissal and cleanup. Read the persistent report through any member with `start report`.
