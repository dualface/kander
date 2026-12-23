# Retiring task groups and orchestration

Use this procedure on the **server host and every client host** before upgrading an existing installation to a build without group execution. The transitional build supports both the original workflow and an explicit, permanent switch. Installing it leaves existing authority unchanged. Only the administrator can attest that everyone has stopped using the old workflow. Neither command grants execution authority.

## Protocol 17

The removal build introduced protocol 17 for both ends of the connection; current builds use protocol 19. Upgrade the server, clients and workers together. A new installation creates a sealed registry. On its first start the removal build seals an existing unsealed registry by itself and logs a warning; no command is needed. It still refuses to start when `projects.json` is missing from an initialized data directory or cannot be read strictly. It does not scan historical group records at startup: a project that cannot be opened is reported `not_ready` on its own while the other projects serve, and an occupied unregistered directory is refused when a project registers it. Offline `kander server maintain` and offline imports open the data directory the same way and seal it too. Importing a v1 board that contains legacy task groups, checkpoints, or `dispatches/` records succeeds on both local and remote upload paths without blocking the project or ordinary cards: completed task groups stay read-only as history, unfinished task groups are imported and listed in `unfinished_task_groups` with a conversion prompt (see `snippets/legacy-group-conversion.md`), and problems confined to legacy task group cards or group records are reported as import warnings. Cards that still carry `TASK_GROUP`, `DISPATCH_ID`, or `EXECUTION_EPOCH` do not stop the server: every claim or write of such a card is refused with `board_rejected`, except a move to `archived` or `trash` under the usual move rules, a `kander update` of `spec.md` that removes those legacy group fields (permitted without an active claim when no active holder holds the card and no unfinished ordinary card still references the group; the card then becomes an ordinary card), and the lease bookkeeping of an existing claim. Ordinary cards whose existing `PREREQUISITES` reference a completed task group work normally (`pick`, `start`, `update`, and `done`), while references to an unfinished task group block `start` with the unfinished member IDs and the conversion prompt; adding new `TASK_GROUP` headers or new group `PREREQUISITES` references remains forbidden. The drain and seal procedure below remains available for installations that need a checked, attested switch.

After upgrading, use the inventory commands below for inspection. Old task groups, dispatches, coordinator leases and orchestration sessions confer no authority. Historical cards and retained evidence remain readable. Use a single task or an explicitly authorized [shared worktree handoff](handoff-contract.md) for new work.

When a sealed project reopens with pending events from the transitional build, outbox recovery preserves the original event types, order and deduplication keys. Only durable outbox records can replay retired group and dispatch events. New writes and subscription filters still reject these types.

## Prepare and inspect

1. Announce a maintenance window. Stop creating groups, references to groups, orchestration sessions, schedules and remote starts. Restrict access to the service while draining work. Inventory service instances, checkouts, users, client homes, external launchers and machines that may return from offline use. Include hosts outside the heartbeat list.
2. On each host use the transitional binary under each account with its own configuration and client home. Run the following in each relevant checkout, including unregistered ones.

   ```sh
   kander host retirement --json
   ```

   Schema 1 returns the local `client_id` when present, `records`, `config_keys.scope`, `config_keys.overlay`, `registered_overlay_keys` by namespace and `manual_check_required: true`. Records identify the namespace and execution. A `session` contains project and task IDs, a `group_credential` names its group in `tasks`, and a `launch` gives the orchestration journal phase. No token, prompt, plan text or configuration value is needed. The inventory spans all servers in that client home. Match namespaces to registrations and confirm the owner of ambiguous records.

   Check live agents, terminals, local plans and any queued retries with the owner. A prepared or launching receipt may represent a real process. A complete launch receipt proves neither a live agent nor its exit. Resolve uncertain launches on the original host before retrying. Never replay a plan as a start authorization. Confirm the old work has ended and obtain an explicit decision before closing a session or cancelling a launch. Retain the records. Missing files, an offline host, an inaccessible registration or an unverified process leave the check incomplete. **Do not confirm the hosts** until all unknowns are resolved, even if the command succeeds with an empty inventory.

3. Pause executors and workers. Prevent automatic restarts and client self-start, stop the server, and take a restorable backup of the entire data directory including SQLite sidecars, registry, control files and keys. Preserve matching client homes, configurations, worktrees, repositories and refs. Test recovery on an isolated copy.
4. With the server stopped, use its actual absolute data directory.

   ```sh
   kander server retirement --data /srv/kander --json
   ```

   Both inspections return JSON even in text mode. The server takes the exclusive data lock and uses read-only SQLite snapshots. It performs no migration, lease expiry, dispatch, dismissal or cleanup. An initialized empty server can have zero projects. Resolve unfinished migrations with a compatible build before continuing.

## Interpret the report

Schema 1 lists `projects` with `project_id`, `name`, `blockers`, optional `read_error`, `history` and `integrations`. Each blocker has a `reason` and relevant `task_id`, `group_id`, `reference` and `state`. A result like the following requires further work.

```json
{
  "schema_version": 1,
  "server_ready": false,
  "sealed": false,
  "hosts_confirmed": false,
  "known_clients": [],
  "projects": [{
    "project_id": "p-2a97516c354b6884",
    "name": "demo",
    "blockers": [{
      "reason": "group_member",
      "task_id": "20261219-draft-task",
      "group_id": "20261219-old-group",
      "reference": "TASK_GROUP",
      "state": "backlog"
    }]
  }]
}
```

Exit 0 means the inspection succeeded and server checks passed. Exit 1 covers blockers and operational errors. Exit 2 covers usage errors. A failed read, lock conflict, missing result or unknown schema cannot establish readiness. The server sees persisted project work and the client IDs in its host registry. `known_clients` is a hint. A server has no global session registry. Standalone orchestration can leave only host-local records. Before sealing, `server_ready: true` still requires a separate host check. After sealing, `hosts_confirmed` records the administrator's assertion at the switch.

## Drain on a compatible build

While `sealed` is false, restart the compatible service as necessary and resume only the work needed to resolve the findings. Use the existing authorization and recovery procedures. Repeat the host inventory and stop and back up again after any change.

| Findings | Action before another inspection |
| --- | --- |
| `group_member`, `group_dependency` | Check the original spec even for drafts without checkpoints and references to absent groups. Finish the work, or obtain a decision to cancel, archive or revise the draft and its dependencies. Preserve terminal history. |
| `checkpoint_*`, `start_unconfirmed`, `execution` | Reconcile the checkpoint against the card revision and actual launch outcome. Finish active work including ordinary and shared executions before changing the protocol floor. A predecessor still marked `handed_off` is settled when its chain has a valid completion receipt. |
| `group_lease`, `task_lease`, `start_order`, `operation` | Verify agent and order state on the owning host. Resolve the original request with its original identity, settle or explicitly cancel the order and release the lease through the compatible workflow. Expiry alone cannot establish that a writer stopped. |
| `dispatch`, `dispatch_binding`, `dispatch_request`, `review`, `review_run`, `review_publication` | Check the dispatch round and acknowledgements, review plan and publications. Settle, complete or explicitly abandon through the original workflow. |
| `integration`, `integration_execution` | Compare the recorded target, execution, commit and observed remote tip. Recover the same operation and verify its final result before any retry. An uncertain push can already have succeeded. |
| `read_error` or command failure | Preserve the data, resolve access, migration, missing registrations or inconsistent records on a compatible copy and inspect again. Never delete a project to pass the check. |

## Switch and recover

Keep all clients, workers, executors, service managers and external launchers paused. With explicit authorization and all hosts verified, run once on the server host.

```sh
kander server retirement --data /srv/kander --seal --hosts-confirmed --json
```

The command reacquires the same lock used by startup and offline imports, rereads the registry and repeats all checks before publishing the seal. An earlier report grants no permission to skip this step. New projects and imports participate. Any blocker leaves the legacy format intact. The switch atomically replaces the `projects` array in `projects.json` with an object holding `format: retired-groups-v1` and the original `entries`. Binding revisions survive. Earlier binaries refuse this representation. The server preserves it on registration and rebinding.

After an interruption or an uncertain result, keep writers paused and run inspection again. Require success and **all three** of `server_ready`, `sealed` and `hosts_confirmed`. Repeating a seal validates the sealed state. A sealed startup opens each project on its own; one that cannot be opened stays `not_ready` without stopping the others. After a failed registration, retry it on restart. The check permits unregistered directories only when the server can verify that they contain no tasks or unresolved work. Unreadable or occupied directories require investigation. New ordinary work and shared handoffs may span subsequent restarts. Group execution, new group membership, new group references, dispatch proposals and coordinator writes stay disabled; v1 board imports still accept legacy task group history and unfinished task groups for Agent-guided conversion (`snippets/legacy-group-conversion.md`), with no automatic conversion or fallback execution.

Before sealing, rollback uses the compatible binaries with matching data. After sealing, there is no in-place downgrade. For an authorized rollback, isolate the installation, preserve the post-switch state, reconcile all subsequent work and remote pushes, and restore the **complete matching pre-switch backup** with compatible binaries. Verify it before re-enabling clients. Never replace just the registry or replay old session plans.

## Transitional protocol and history

Upgrade the server to the transitional build first, then clients and workers, and restart them after sealing. Negotiate through `GET /api/v1/version` before opening a session. The compatible range is 5 through 16. Shared task reads, writes and cleanup require at least 15, including lists and snapshots containing shared tasks. Use worker order protocol 5 for all shared orders, including manual starts. Older workers can still receive eligible standalone orders. After sealing the minimum is 16 for all domain requests, including worker heartbeats and retries. An old peer gets HTTP 412 (`protocol_incompatible`). Protocol 16 clients mark an unsealed negotiation with `Kander-Orchestration: compatible` and old coordinator contexts with `Kander-Orchestration: legacy`. This applies to ordinary requests, local online imports and remote upload imports. A sealed server refuses both markers and coordinator proof headers. Embedded callers must renegotiate after restart and discard pre-switch plans. This is a compatibility check within the existing trusted network model.

Use `kander show TASK` and `kander show TASK --document PATH` for retained text, dependencies and review documents. For offline inspection use `kander server export --data /srv/kander --project demo --out /secure/demo --include-meta` and protect that export as private data. The retirement report projects terminal group membership and references, original review indexes, `pruned_runs`, `compacted_runs` and retained integration executions with target, phase, commit and observed target. Retention receipts explain intentional removals. No missing original is reconstructed. Preserve the original database for history. Importing a v1 board with legacy task groups preserves completed groups verbatim as read-only history and imports unfinished task groups with `unfinished_task_groups` and an Agent conversion prompt so neither the project nor ordinary cards are blocked.

## Contract for the removal build

- Keep both inventories, the locked seal and sealed startup validation. Seal an existing unsealed installation automatically at startup, keep remaining group cards read-only and refuse their claims and writes. Initialize genuinely new data in the sealed format. Preserve the registry shape, project identities, read-only historical projections, document and receipt readers, retention semantics and version floor.
- Keep group fields and prerequisite IDs readable in old specs, and accept v1 board imports containing legacy task group history or unfinished task groups (recording warnings for legacy group defects and prompting Agent conversion for unfinished groups). Reject new legacy membership, new group references, and group/coordinator execution controls. Preserve the independent execution, review, Chat and explicit scheduling paths. Never interpret old plans or local session files as start authority.
- The transitional configuration still supports orchestration for draining. Inventory projects global and overlay trees independently in memory, excluding only `orchestrator_agent` and `models.orchestrator` before validating the remaining configuration. The removal build must drop those fields from defaults, routing, validation, effective output, installer and doctor prompts. Treat existing values as ignored keys under [forward compatibility](config-forward-compat.md), retaining them on unrelated writes and repairs, including sparse overlays. Preserve unknown keys, all four execution levels, PMQA, Security and Chat. Do not copy old settings to another role or rewrite files on repeated upgrades.
