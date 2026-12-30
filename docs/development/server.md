# Service API, embedding and server

Keep transport types in `api`. See [embedding](../embedding.md) for the public packages and [board storage](board.md#storage-and-upgrades) before changing persisted formats.

## `api`

The `/api/v1` wire contract (including secret-free server information, authenticated loopback shutdown, and the authenticated loopback import and trusted-network upload contracts, results, progress and stream lines) shared by `kander server` and the client: resource and request types, stable error codes (including `route_not_found`, `method_not_allowed`, and `event_hop_limit`), header names, protocol 19 as both the minimum and maximum, typed event envelope/constants/query/history types (`events.go`, with `TaskID` stream filters in `EventStreamOptions` and `EventHistoryOptions`), identity validation, canonical local repository identities and protocol-6 registration fields (`local` / `mode`), the project name rule with the pure derivation of the first project ID and directory name from it (a rename keeps both), the project policy resource and its write request (`policy.go`), the host heartbeat, host list, and start order resources, routes, codes, and windows (`host.go`), and the Git reference names derived from project, task and generation (the evidence refs and the task branch `kander-task/<project-id>/<task-id>/g<generation>`, which stays outside `refs/heads/kander/`); no behavior, imported one way by both sides.

## `server`

Embeds the board service with a host-owned HTTP lifecycle, a route inventory, route and assignee-value authorization hooks, caller attribution, per-instance logging of board remarks, event hook policy (`HooksPolicy` / `ServerHooksPolicy`), event retention options (`EventMaxAge`, `EventMaxRows`, `MinPinnedEventSeq`), and bounded in-process per-project (`Subscribe`) and cross-project (`SubscribeAll`) event subscriptions.

## `client`

Public typed service client (including project/global event streaming and history queries) and process-wide default transport for newly created Kander clients.

## `cli`

Builds and runs the full Kander command tree with an optional default transport, additional host commands, `Options.NoWeb` (omits built-in `web` before collision checks), and process-wide embedding installation controls (`Options.Install`: ignore Homebrew kander, skip server handling, skip worker service installation; applied only after successful command validation).

## `internal/client`

The REST client of `/api/v1`: protocol handshake, read-only server project listing and lookup by name, idempotency keys reused across transport retries, claim headers, host heartbeats and start orders (`client.go`), and Protocol 19 project/global event stream and history queries; never touches a local board.

## `internal/server`

`kander server`: the single-instance data directory lock, project registry (sealed registry enforcement since Protocol 17 and `kander server retirement` offline inspection/sealing; project IDs and directories derive from the first name and never change on a rename (`rename.go`), origin and local repository registration rules, lock-held in-flight binding blockers (`binding_work.go`), explicit repository rebinding with compare-and-swap and idempotent audit recovery (`binding.go`, `binding_audit` table in `project.sqlite`, the atomic `binding_revisions` registry map), local start-order host restrictions; a bound repository refuses another; `ListProjectsOffline` reads them for `kander project list --data`), per-project SQLite boards (`projects/<name>-<hash>/project.sqlite`) below the data directory, claims (`claims` table) with leases, generations, derived tokens and takeover handoffs, linear shared-worktree handoff records, origin-host stop-write confirmations, `StartAuthorization`, `SuccessorStartIntent`, and supervised finish/report records, service control records and completed mutation receipts (`receipts` table) staged in single `project.sqlite` transactions, durable launcher record/revision cursors and monotonic executor-evidence checks across restarts, service-clock observation tickets for adoption, execution-bound note requests and answers, jointly confirmed review publications and runtime originals, the residual ledger routes (`residuals.go`) and the ledger activation at project open (`project_meta`), the project policy store (`policy.go`: `project_policy` and `project_policy_audit` tables in `project.sqlite` with void rows after a crash, compare-and-swap writes and idempotent retries), the host registry (`hosts.go`: `hosts.json`, heartbeats on the server clock with a long poll for the host's start orders, host name and client ID conflicts) and the start orders (`start_orders.go`, `start_order_kernel.go`: `start_orders` table in `project.sqlite` decided by the `startorder` kernel, the order change staged in the claim, confirmation, rollback, takeover, release, termination, and recovery transactions, a sweep that expires orders and fails those of lost hosts, `start_order_changed` events), authenticated generation/version-bound Git delivery attestations, idempotency receipts with crash inspection (liveness observations keep one receipt slot per execution), transactional event outbox (`event_outbox` table drained into `<data>/events.sqlite`), startup recovery before readiness with automatic synchronous migration of legacy v2-beta `board/` projects into `project.sqlite` (streaming non-spec documents on write, preserving `board.v2-legacy`, writing `<data>/startup-progress.json` every 5 seconds and final `ready`/`failed` before lock release; one project failing to open or migrate leaves only that project unavailable with `not_ready`, with background retries for ordinary open failures and restart-only retry for failed legacy migrations; offline maintenance and offline import fail with the opening error only for their target project), foreground serving with JSON logs (the first lines are one warning per ignored configuration item; a polling request that succeeds in less than a second is logged at DEBUG), independent private administration keys, graceful signal/HTTP shutdown, v1 board import offline, through authenticated loopback, or via a bounded trusted-network upload (optional newline-delimited JSON progress, project-lock serialization, atomic single-transaction merges into non-empty projects with per-snapshot `import_records` receipts and optional conflict skipping, the default `SIZE` of cards that lack one, and closed-card check problems accepted as warnings), the `kander server import` progress output and Ctrl+C handling, read-only directory export (`kander server export`, `export.go`, `export_publish.go`), optional offline `kander server maintain` (manual legacy v2-beta `board/`-to-`project.sqlite` migration/check and `--reset-events`), offline listing, and the HTTP routes, including the read-only cleanup scope for Git evidence refs of terminal cards (done, archived, trash); reuses `internal/board` SQLite transactions and never runs Git; see [Distributed server](../distributed-server.md).

## `internal/server/eventstore`

Server-wide durable SQLite event log (`<data>/events.sqlite`, WAL mode, transactional outbox replay, keyset-paginated stream/history queries with project/type/task/time filters, retention pruning with pinned-floor protection, zero-write dry-run estimation, WAL checkpointing, and corrupt-store backup/reset).

## Events and hooks

### `internal/hooks`

Shared event hook kernel: Schema v1 definition loading and validation, `{def_dir}` containment and `secret_file` Unix `0o077` permission checks, durable SQLite delivery queue (`dispatch.sqlite`) with zero-write read-only inspection and replay deduplication, Webhook (HMAC-SHA256 + SSRF dial control) and Exec (process-group kill + loop-prevention env) drivers, and the dual-host dispatcher shared by `internal/server` and `internal/worker`.

### `internal/hookcmd`

`hook list/show/check/test/deliveries/retry/replay/reload`: board-free CLI registered via `internal/commands` (keeping `internal/cli` free of `internal/server/*` imports) with `skipsVersionRefresh` read-only hygiene, online loopback admin calls via `internal/servicectl`, offline `server.lock` safety for server `retry`/`replay`, worker `replay` with `403` per-project fallback, redacted previews/`--fire` testing (supporting `--event-file -` and `--schema`), and H4 worker-service hints; see [Event hooks](../event-hooks.md).

### `internal/eventcmd`

`event list/tail`: read-only Protocol 19 event history and live NDJSON streaming CLI registered via `internal/commands` (exempt from version refresh and preserving empty project overlays, never writing `client-id`, registering projects, or self-starting services); single-project queries route to `/api/v1/projects/{id}/events*`, multi-project/`--all-projects` route to `/api/v1/events*`.
