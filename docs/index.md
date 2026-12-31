# Kander documentation

For changes to Kander, start with the [repository guidelines](../AGENTS.md) and [contribution process](../CONTRIBUTING.md). Follow the [agent guide](agent-contributing.md) for pull requests.

## Getting started and upgrades

- [What's New in Kander 2.0](whats-new-2.0.md) — overview of Kander 2.0 highlights, differences from 1.x, detailed documentation links, and event hooks (`kander hook`), with Simplified Chinese (`-cn`), Traditional Chinese (`-tw`), Japanese (`-ja`), and Korean (`-ko`) translations.
- [Upgrading Kander from 1.x to 2.0](upgrade-v1-to-v2.md) — upgrading from Kander 1.x to 2.0, one-key TUI import and the 3-step `kander migrate` wizard, configuration and Project Policy boundaries, importing `kanban/` boards, and troubleshooting, with Simplified Chinese (`-cn`) and Japanese (`-ja`) translations.
- [Installation and permission boundaries](install-and-permissions.md) — self-install and PATH copy, task files, review-private permissions, and the reparse-point and ACL boundaries of configuration, board, and Git exclude.
- [Rules packages](rules-packages.md) — rules package archive format, version and applicability rules, validation limits, local source determination, crash-safe installation, and `doctor`/version-refresh/`help`/`uninstall` behavior.
- [Configuration written by a newer version](config-forward-compat.md) — which unknown keys and values the loader ignores or downgrades, what stays strict, how doctor and `config` report it, and how saves keep it.
- [Retiring task groups and orchestration](group-retirement.md) covers `kander host retirement`, `kander server retirement`, the protocol 16 migration boundary and operation since protocol 17, the locked registry switch, retained history and rollback.

## CLI, settings and embedding

- [Command help](command-help.md) — the contract-generated help, its content sources, text and JSON formats, and the tests that pin it.
- [JSON output](json-output.md) — the global `--json` flag, the result and error objects, the stable error codes and their priority, notices, streaming commands, interactive forms, and where each command contract describes its result object.
- [Check command](check-command.md) — board and liveness routing, `delivery`/`overlap` Git analyzers, JSON contracts, GitPath encoding, exit codes, and platform-neutral verification.
- [Board snapshot](board-snapshot.md) — the `kander list --json` schema, field types and value sets, agent observation, and the `change_token` rule.
- [Embedding Kander v2](embedding.md) — the public Go packages, request hooks, in-process events, and client and command integration.
- [Project policy](project-policy.md) — the four configuration values a server keeps per project (branch mode, review stages, agent language, issue result handoff), the separation of global defaults and project settings in the terminal and Web UI, the policy routes, epoch and revision, the audit log and crash recovery, the client cache and refresh function, the merge order, initialization, and the read paths an embedding host must restrict.
- [Client project binding change guards](project-change-guards.md) — the shared `internal/remote` read-only by-ID lookup, cross-server continuity verification (`CreatedAt` and trusted policy `Epoch`), `clientprojectchange` Lean 4 decision kernel, confirmation/drift/reset gates, model-vs-I/O boundary, and consumer integration guides for rename sync, explicit Git `origin` sync, and changing project-level `server.url`.

## Cards, decisions and reviews

- [Request cards](request-cards.md) — optional creation descriptions, protected request records, validation, and list and access facts.
- [Directory cards and migration](directory-cards.md) — SIZE, the read-only transition, the maintenance window, and per-stage recovery.
- [Task decision records](decision-records.md) — decision policy, immutable audit records, API routes, attribution, and CLI.
- [Review disposition and completion gate](review-disposition.md) — plans, unplanned batch resolution, receiver interpretation of readable reports, author records (with the rejection `ground`), batch aggregation, Git evidence, and the done gate.
- [Review evidence and recovery](review-evidence.md) — run/batch identity, originals, per-card publication, indexes, and consumption interfaces.
- [Review runtime isolation](review-runtime-isolation.md) — reviewer entry and per-reviewer read-only posture, prompt delivery into the review runtime, process collection, and the runtime directory contract.
- [Card transactions and recovery](card-transactions.md) — `project.sqlite` single-store ACID transaction model, revisions, controlled commands, legacy ledger rules, and the retired file-WAL architecture note.
- [Write guard](kanban-write-guard.md) — guard-write integration and capability boundaries.
- [Original reproduction acceptance mapping](recovery-regressions.md) — the 13 original bad behaviors, their owning regressions, and cross-module recovery acceptance.

## Agents, terminals and delivery

- [Agent definitions](agent-definitions.md) — Schema v2 standalone agent plugin format, two-layer registry (`embedded < global`), wrapper script `KANDER_*` contract, session policies, hook catalog, and `kander agent` diagnostics.
- [Multi-model routing](multi-model-routing.md) — routing principles for four execution tiers and per-role and combined reviewers, example profiles, and why concrete model names stay in configuration.
- [Launch, delivery, and terminal cleanup](launch-and-delivery.md) — start metadata and rollback, launchers and `auto` resolution, task files and command-line encoding, herdr session reporting, resume and takeover, the notify probe classes and delivery primitives, dismiss topology gates, and check liveness classification.
- [Terminal backends](terminal-backend.md) — the `internal/terminal` operation set, the `WINDOW` address contract, capability flags, session identity resolution, error classification, and the rule that callers reach terminals only through `terminal.Backend`.
- [Terminal definitions](terminal-definitions.md) — the declarative definition format (launchers, requires, steps, conditions, candidates, rows and session-aware reverse lookup, error classification, hooks), the search path and precedence, versioning, the fixed no-scripting boundary, and contributor conformance checks.
- [Output parsing](output-parsing.md) — declarative `source`/`format`/`select`/`parse`/`join`/`success`, line conditions, and `{name}` / `{{` `}}` placeholders.
- [Probe deadlines and cancellation](probe-deadlines.md) — single-card and batch budgets, the concurrency cap, observation identity and validity, the context API, process reaping, plus system I/O and platform verification boundaries.
- [dsh launcher](dsh-launcher.md) — the `dsh` launcher, the `kander-dsh` plugin architecture, panes and IDs, the carrier host, the socket protocol and version check, the JavaScript interface, installation in dsh Web and Desktop, and limits.
- [dsh Kander view](dsh-kander-view.md) — the plugin's Kander view in dsh (board, Start, agent terminal tabs, focus, two hosts), the plugin configuration and `kander` lookup, the HTTP routes and the event-stream output, and the page implementation.

## GitHub issues

- [GitHub issue import](github-issue-import.md) — source key and idempotency, snapshot schema and limits, the snapshot cache, attachments, label mapping, card contract, the takeover session and its evidence, recovery, and the threat model.
- [GitHub issue results](github-issue-results.md) — work sets and the completion handoff, completed-result assessment, controlled comments and close decisions, local coordination and uncertain-write recovery.
- [Distributed issue results](distributed-issue-results.md) — server-owned issue result state and reconciliation across hosts.

## TUI and Web

- [Workflow chart](workflow-chart.md) — the main-path workflow model, conditional stage visibility, independent review loops, and wide/compact rendering.
- [TUI board refresh](tui-board-refresh.md) — targeted TaskPayload, asynchronous board/detail reads, generation/sequence, pendingWork coexistence, and the process-local summary cache.
- [Local Web UI](web-ui.md) — `kander web` local browser replica of the terminal kanban, listen and Host allow-list security model, BFF/Protocol 19 SSE overview, `web/` React/Vite build embedded via `internal/web/dist/`, and `cli.Options.NoWeb` embedding isolation.
- [Web UI Design System](web-design.md) — UIv2 design rules, single-source `light-dark()` tokens, Kander extension tokens, bundled Inter and JetBrains Mono fonts with OFL licenses, inline SVG icons, and responsive breakpoints.

## Service, events and distributed work

- [Distributed server](distributed-server.md) — the v2 server/client split, data directory, protocol and error codes, idempotency, claims, leases, generations and takeover, collaboration requests, the residual ledger, events, project rename/rebind/set-server flows, the server and worker services of `kander service`, and the planned stages.
- [Event hooks](event-hooks.md) — Schema v1 event-driven hooks (`kander server` and `kander worker` dual-host dispatcher), Webhook and Exec CLI drivers, loop prevention, `kander hook` management, and `kander event` piping.
- [Subscription facts](subscription-facts.md) covers task selection, revisions, integrity warnings, deadlines, bounded probing and output.
- [Distributed integration](distributed-integration.md) — single-card integration leases, delivery verification, and service-backed target advancement.
- [Linear worktree handoff contract](handoff-contract.md) — `HANDOFF_TO`, `handed_off`, derived chain roles, pre-execution freeze, immutable handoff records, origin-host stop-write confirmations, explicit `StartAuthorization`, durable `SuccessorStartIntent`, protocol 19 / start-order protocol 5, and error codes.
- [Cumulative tail delivery](handoff-contract.md#cumulative-tail-delivery) covers the frozen chain in `internal/board`, review inputs and verification, `launch.DeliverShared`, `remote.SharedHost.CompleteTail`, the signed completion transaction and its use by prerequisites, issue progress and cleanup.
- [Shared worktree execution](handoff-contract.md#host-execution-and-recovery) covers the internal Linux supervisor, signed drain receipts, the `remote.SharedHost` journal and same-execution recovery, operator-pinned host signatures in `internal/handoffproof`, stage evidence, retention and authorized rebuild.
- [Scheduled execution and reports](handoff-contract.md#scheduled-execution-and-reports) covers the start subcommands, confirmation in the TUI and Web UI, signed recovery, the per-chain dismissal journal, cleanup and durable reports in `internal/remote` and `internal/server`.
- [Authorized scheduling](handoff-contract.md#authorized-scheduling) covers protocol 19, host order protocol 5, `api/schedule.go`, `client/schedule.go`, transactional authorization and reconciliation in `internal/server`, host checks and signed pending handoff recovery in `internal/worker` and `internal/remote`, and supervised starts and receipt reconciliation in `internal/launch`.

## Verification and measurement

- [Formal verification](formal-verification.md) — the Lean state machine definition language, semantics and generic theorems, proof obligations, the generated Go interface, differential vectors, the check command and CI job, the trust boundary, adding a machine, and the v2 state machine inventory.
- [Production workflow entry coverage](workflow-entry-coverage.md) maps HTTP and background operations to code and evidence. The [unified refinement](formal-verification-unified-refinement.md) and [progress](formal-verification-unified-progress.md) guides describe the modeled operations and their assumptions.
- [Composite state model test](model-test.md) — the bounded search over card flow, reading a failure, adding a transition, the dead-end allow list, and the invariant registry.
- [Execution token measurements](../scripts/execution-tokens/usage.md) covers local data selection, rule fingerprints, counter reconciliation and comparison groups.

## Releases

- [Release process](development/releases.md) covers both release channels, signing, recovery and publication.
- [Release gate shards](release-gate.md) — the shard plan of `release-gate.yml`, its entries and rules, the common and rest shards, running a shard, and regenerating and comparing the plan.
- [Notarizing macOS releases](macos-release.md) covers the desktop keychain profile, signing, Apple submissions, ticket checks and resume.
- [Windows Microsoft Store (MSIX)](windows-msix-store.md) — the MSIX package and its manifest, Store install behavior (no self-update, no PATH copy), the packer and the MSIX workflow, package identity variables, sideload verification, submission materials, and unverified items.
