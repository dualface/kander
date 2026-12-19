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
  - It never satisfies `PREREQUISITES`, never triggers issue completion (`WorkSet.Ready()`), never triggers auto-archiving/pruning, and never marks evidence cleanup ready (`GET .../evidence-cleanup` returns `Ready: false`).
  - Only `handed_off -> archived | trash` is permitted after handoff; returning to `working`, `todo`, `review`, or `done` is rejected.
  - If a successor is missing, cancelled, or trashed, the predecessor remains preserved in `handed_off`, pending/ordered intents and bound start orders are cancelled, and the predecessor is never auto-promoted to `tail`.
- **Origin-host stop-write confirmation** (`POST /api/v1/projects/{project}/tasks/{task}/handoff/stop-write`) is a separate server-clocked step:
  - `POST .../handoff` releases the predecessor's task write claim and issues a dedicated, stop-write-only HMAC proof token (`stop_write_token`, persisted locally outside claim credentials via `internal/remote/handoff_proof.go` so worker released-claim cleanup never erases it and it can never authorize task writes).
  - Confirmation requires authenticated origin-host credentials (`Kander-Client-Id == record.HostClientID` plus either `Kander-Handoff-Stop-Write-Token` or the predecessor's HMAC-derived `Kander-Claim-Token` and `Kander-Claim-Generation`) matching `(to_task_id, from_generation, worktree_id, handoff_commit)`.
  - Confirmation carries a bounded server-clock TTL (default 5 minutes, maximum 30 minutes) and can be refreshed across host restarts using the dedicated stop-write proof token.
- **Uniform successor claim and recovery gate**: Every claim, start-order, and recovery entry (`POST .../claim`, `POST .../start-orders`, `POST .../takeover`, `POST .../reclaim`) verifies:
  - The predecessor is in `handed_off` with a matching `HandoffRecord` (no skipping predecessors) and matching frozen `worktree_id` / `head_base_commit`.
  - Baseline delivery registration (`purpose: "baseline"`) binds and validates `head_base_commit` (for head) and predecessor `handoff_commit` (for successors) against the frozen chain so startup, baseline registration, and handoff commit consume one commit.
  - An origin-host `StopWrite` confirmation exists, matches the handoff record, and has not expired (`stop_write_required` / `stop_write_expired`), including on `takeover` and `reclaim`.
  - The target host matches `record.HostClientID` (`held_by_other`).
  - Successor claims inherit the frozen chain's `BranchSnapshot` rather than recomputing from live project policy after a policy switch.
  - Optional `handoff_check` fields match server evidence (`handoff_conflict`).
  - Automatic `StartOrder` creation resolves non-empty authorization constraints (`agent`, `launcher`) against the target host's advertised capabilities and persists them on the order; explicit manual `StartOrder` requests never inherit existing `authorization_id` or `intent_dedupe_key`.
  - Claims bound to a `StartOrder` inherit the order's `start_mode`, `authorization_id`, `intent_dedupe_key`, `handoff_check`, and execution target, validate actual `owner` and `launcher` against both the order and `StartAuthorization` (failing closed when a constrained field is omitted), and re-verify live host `order_protocol >= 3` on order accept, failure reporting, and bound claim (while keeping user order cancellation available).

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

## Protocol Compatibility and Error Codes

- **Client protocol**: `api.HandoffProtocolVersion = 13` (`api.ProtocolVersion = 13`). Clients advertising protocol `< 13` are rejected (`protocol_incompatible`, HTTP 412) on all handoff routes, on writing `HANDOFF_TO` to `spec.md`, and on writes targeting any handoff participant card, while standalone cards and legacy task groups remain compatible.
- **Worker start-order protocol**: `api.HandoffStartOrderProtocol = 3` (`api.StartOrderProtocol = 3`). Workers reporting `OrderProtocol < 3` are rejected (`host_unsupported`) for handoff start orders.
- **Stable error codes**: `handoff_invalid`, `handoff_conflict`, `stop_write_required`, `stop_write_expired`, `authorization_required`, `authorization_revoked`, `contract_drift`.
- **Canonical events**: `handoff.recorded`, `handoff.stop_write_confirmed`, `handoff.intent_changed`, `start_authorization.created`, `start_authorization.revoked`.

## Formal Verification and Downstream Integration

The core handoff invariants are formalized and proved in [HandoffContract](../formal/KanderFormal/Machines/HandoffContract.lean) and [HandoffContract proofs](../formal/KanderFormal/Proofs/HandoffContract.lean), with generated Go kernel `internal/statemachine/handoffcontract/zz_generated.go`, and integrated into the unified production route model ([workflow-entry-coverage.md](workflow-entry-coverage.md)). Ordinary CLI/TUI `start` and manual `claim` refuse handoff cards until downstream shared-worktree runtime, host execution, and auto-advance orchestration steps connect the client side.
