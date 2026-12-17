# kander hook

Source: new in this file

## Purpose and users

Lists, inspects, validates, tests, retries, replays, and reloads local and server event hooks. Used by the user to operate event hooks.

## Syntax

```text
kander hook list [--scope worker|server|all] [--data DIR]
kander hook show <name> [--scope worker|server] [--data DIR]
kander hook check [<name>] [--scope worker|server|all] [--data DIR]
kander hook test <name> [--scope worker|server] [--data DIR] [--event-file FILE | --type TYPE [--project NAME] [--task ID] [--state STATE] [--prev-state STATE]] [--fire]
kander hook test --schema
kander hook deliveries [<name>] [--scope worker|server|all] [--data DIR] [--status pending|running|retry_wait|succeeded|dead] [--limit N]
kander hook retry (<delivery-id> | --hook <name> --dead) [--scope worker|server] [--data DIR]
kander hook replay <name> (--event-id ID | --since TIME [--until TIME]) [--limit N] [--scope worker|server] [--server URL] [--data DIR]
kander hook reload [--scope worker|server|all] [--data DIR]
```

## Arguments

- `list`: list configured hooks across the selected scope(s) with load status, cursor summary, and delivery counts.
- `show <name>`: print the sanitized definition, cursor state, and delivery counts for one hook.
- `check [<name>]`: validate hook JSON files, executable containment and existence, `secret_file` permissions, and host-role constraints; warns when enabled workstation hooks exist without an installed worker service.
- `test <name>`: evaluate `match` rules and preview sanitized webhook or exec delivery without side effects; pass `--fire` to execute one live delivery.
- `deliveries [<name>]`: list recent deliveries across the selected scope(s), optionally filtered by hook name and status.
- `retry`: requeue one delivery by `<delivery-id>` or all dead deliveries of `--hook <name>` with `--dead`.
- `replay <name>`: enqueue historical matching events for `<name>` into `dispatch.sqlite`; `--scope server` is strictly offline and requires an exclusive `server.lock`.
- `reload`: reload running server hooks online or run an immediate validation pass for worker and offline server scopes.
- `--scope worker|server|all`: select workstation worker hooks, local server hooks, or both (`list`, `check`, `deliveries`, `reload` default to `all`; `show`, `test`, `retry`, `replay` accept `worker` or `server`).
- `--data DIR`: server data directory override for server-scope operations; defaults to the configured local server data directory.
- `--event-file FILE`: read a JSON event payload (a single `Event` object or a single-event history page from `kander events list --json`) from `FILE` (or `-` to read from standard input, at most 1 MiB) for `test`; mutually exclusive with `--type` and inline event fields.
- `--schema`: with `test`, print the JSON input schema of `--event-file`; mutually exclusive with positional arguments and other flags.
- `--type TYPE`: synthetic event type for `test`.
- `--project NAME`: synthetic event project name for `test`.
- `--task ID`: synthetic event task ID for `test`.
- `--state STATE`: synthetic event target state for `test`.
- `--prev-state STATE`: synthetic event previous state for `test`.
- `--fire`: execute one live delivery during `test` with `source: "hook-test"` and `hop: 0`.
- `--status pending|running|retry_wait|succeeded|dead`: filter `deliveries` by delivery status.
- `--limit N`: maximum items returned or replayed (`deliveries` default 50, max 500; `replay` default 100, max 1000).
- `--hook <name>`: hook name for `retry --dead`.
- `--dead`: requeue all dead deliveries of `--hook <name>`.
- `--event-id ID`: replay a single historical event by ID (`<epoch>:<seq>`); mutually exclusive with `--since` and `--until`.
- `--since TIME`: replay matching historical events at or after RFC 3339 timestamp `TIME`.
- `--until TIME`: upper RFC 3339 timestamp bound for `replay --since`.
- `--server URL`: target server URL for `replay --scope worker`; defaults to registered servers in `host.json` matching `match.servers`.

## Examples

```text
# List hooks across workstation worker and local server
kander hook list

# Inspect a hook definition and its delivery counts
kander hook show --scope server slack-notify

# Validate all hooks and check worker service readiness
kander hook check

# Dry-run a hook against a synthetic task.moved event
kander hook test slack-notify --type task.moved --state review

# Trigger one live test delivery
kander hook test slack-notify --type task.moved --state review --fire

# List dead deliveries for a hook
kander hook deliveries slack-notify --status dead --limit 20

# Requeue all dead deliveries for a server hook
kander hook retry --hook slack-notify --dead --scope server

# Replay historical events for a worker hook from a specific server
kander hook replay desktop-alert --scope worker --server http://127.0.0.1:7979 --since 2026-12-14T00:00:00Z

# Reload server hooks online
kander hook reload --scope server
```

## Preconditions

- Board-free: no project binding (`kander init`) is required.
- Online server commands require a reachable loopback `kander server` serving the target `--data` directory with a readable private `admin-token.json`.
- Offline `retry --scope server` and `replay --scope server` require an existing server data directory whose `server.lock` is not held by a running server.

## Effects

- `list`, `show`, `check`, `deliveries`, and `test` without `--fire` are strictly read-only: they never trigger version refresh, never create or modify `dispatch.sqlite`, and never print secret values (matched dry-runs validate env/URL/signing preparation in memory and redact all secrets in output).
- `test --fire` sends one live HTTP webhook request or executes one local command without writing to `dispatch.sqlite`.
- `retry` and `replay` enqueue deliveries in the target scope's `dispatch.sqlite` (online via loopback admin API for running server `retry`, or under exclusive `server.lock` offline).
- `reload` reloads running server hook definitions online or validates hook files offline.

## Output

- Human-readable lines for each subcommand with all `${ENV_VAR}` secrets and signing values redacted.
- With `--json`: `list` returns `hooks`; `show` returns `scope`, `online`, `name`, `display_name`, `path`, `mode`, `enabled`, `active`, `error`, `definition`, `cursors`, and `counts`; `check` returns `ok`, `checked`, `errors`, `warnings`, `results`, and `warnings_list` (exit 1 when `errors > 0`); `test` returns `scope`, `hook`, `mode`, `matched`, `reason`, `fired`, `event`, optional `webhook`/`exec` preview, and optional `delivery` (exit 1 if `--fire` fails); `test --schema` prints the field table, or with `--json` `{schema_version, command, root_type, fields}`; `deliveries` returns `deliveries`; `retry` returns `scope`, `online`, `requeued`, and `delivery_ids`; `replay` returns `scope`, `hook`, `enqueued`, and `delivery_ids`; `reload` returns `scopes` (exit 1 when any scope has failed hooks).

## Rejections

- Missing subcommands, invalid `--scope`, `--status`, `--limit`, or RFC 3339 timestamps, conflicting flags (`--event-file` with `--type`, `--event-id` with `--since`/`--until`, `<delivery-id>` with `--hook`/`--dead`, `--server` with `--scope server`), or ambiguous hook names without `--scope` exit 2.
- `replay --scope server` while `kander server` holds `server.lock` exits 1 with `server_in_use`.
- Unknown hook names, invalid hook definitions, unreadable admin tokens, or failed `--fire` deliveries exit 1.
