# kander events

## Purpose and users

Queries persisted Protocol 11 event history and tails live server event streams read-only. Used by users, scripts, and integrations without triggering project registration or service startup.

## Syntax

```text
kander events list [--server <URL>] [--project <name-or-id>]... [--all-projects] [--type <pattern>]... [--task <task-id>] [--group <group-id>] [--since <RFC3339>] [--until <RFC3339>] [--after-seq <N>] [--before-seq <N>] [--order <asc|desc>] [--limit <N>]
kander events tail [--server <URL>] [--project <name-or-id>]... [--all-projects] [--type <pattern>]... [--task <task-id>] [--group <group-id>] [--cursor <epoch:seq>] [--since <RFC3339>] [--limit <N>] [--timeout <SECONDS>]
```

## Arguments

- `list`: query persisted historical events in ascending or descending sequence order with keyset pagination.
- `tail`: stream live events as they arrive, optionally starting from a cursor or replaying history from `--since`.
- `--server <URL>`: target server URL override (`http://` or `https://` without query, fragment, or userinfo); defaults to the effective configured server URL.
- `--project <name-or-id>`: project name or project ID (`p-<16 hex>`); repeatable or comma-separated up to 64 values; mutually exclusive with `--all-projects`.
- `--all-projects`: query or stream events across all projects via the global `/api/v1/events*` routes; mutually exclusive with `--project`.
- `--type <pattern>`: canonical event type (for example `task.moved`) or `<domain>.*` wildcard; repeatable or comma-separated up to 64 values.
- `--task <task-id>`: filter events to one task ID.
- `--group <group-id>`: filter events to one task group ID.
- `--since <RFC3339>`: lower RFC 3339 / RFC 3339Nano timestamp bound (inclusive); on `tail`, replays historical matching events from this time before seamlessly handing off to the live stream; mutually exclusive with `--cursor`.
- `--until <RFC3339>`: upper RFC 3339 / RFC 3339Nano timestamp bound (inclusive) for `list`; must not precede `--since`.
- `--after-seq <N>`: return events with `seq > N` on `list`; requires `--order asc` and is mutually exclusive with `--before-seq`.
- `--before-seq <N>`: return events with `seq < N` (`N > 0`) on `list`; requires `--order desc` and is mutually exclusive with `--after-seq`.
- `--order <asc|desc>`: sort order for `list`; defaults to `desc`.
- `--limit <N>`: maximum events to return (`1..1000`, default `100` on `list`; optional positive integer on `tail` that exits `0` once reached).
- `--cursor <epoch:seq>`: resume `tail` after the given canonical cursor; mutually exclusive with `--since`.
- `--timeout <SECONDS>`: bounded wait duration in positive integer seconds for `tail`.

## Examples

```text
# List the 20 most recent task events for the bound project
kander events list --type task.* --limit 20

# Query historical events across all projects as JSON
kander events list --all-projects --since 2026-12-17T00:00:00Z --json

# Stream live events for one project as NDJSON
kander events tail --project demo --type task.moved --json

# Replay events from a timestamp and stop after 5 matching events or 30 seconds
kander events tail --all-projects --since 2026-12-17T00:00:00Z --limit 5 --timeout 30 --json
```

## Preconditions

- A reachable Protocol 11 Kander server.
- Without `--project` or `--all-projects`, the current checkout must be bound to a service project (`kander init`). Passing `--project` or `--all-projects` works from any directory without a project binding.

## Effects

- Strictly read-only: never invokes project registration, never creates `<client-home>/client-id`, never auto-starts `kander server` or `kander worker`, and skips startup version-refresh rule writes.
- Single-project targets (default bound project or one `--project`) derive the project ID locally and call `/api/v1/projects/{id}/events*` to respect per-project embedder authorization. Multiple `--project` values or `--all-projects` call `/api/v1/events*`.
- On `tail`, omitting both `--cursor` and `--since` anchors to the live head without emitting `event_stream_reset`. Subsequent server cursor resets emit an `event_stream_reset` notice and continue from the new cursor. Transient transport errors reconnect silently with bounded exponential backoff (`250ms` to `5s`). `--task`, `--group`, and `--type` are sent to the server and also defensively filtered client-side.

## Distributed project

`kander events` reads the server's durable Protocol 11 event store directly over `/api/v1/projects/{id}/events*` or `/api/v1/events*` using a static read-only client identity without writing host-private state.

## Output

A `handoff.finish_changed` event carries `summary` and `report_command` for the affected member. Text tail output displays both, including for pending cleanup.

- `list`: prints a compact table (`SEQ`, `AT`, `TYPE`, `PROJECT`, `SUBJECT`, `ACTOR`, `SOURCE`) plus a pagination hint when more pages exist, or a localized empty message. With `--json`, prints one `api.EventHistoryPage` object (`epoch`, `pruned_through_seq`, `head_seq`, optional `has_more`, `next_after_seq`, `next_before_seq`, and `events`); a single-event page (such as `--limit 1 --json`) can be piped directly into `kander hook test <name> --event-file -`.
- `tail`: streams one compact event line per event to standard output, flushing each line immediately. With `--json`, streams one raw `api.Event` JSON object per line (NDJSON, directly pipeable into `kander hook test <name> --event-file -`) and emits notices such as `event_stream_reset` on standard error as `{"notice":{"code":...,"message":...}}` following the streaming command contract.
- `tail` exits `0` on Ctrl+C / SIGTERM, when `--limit` is reached, or when `--timeout` expires without `--limit`. When both `--limit` and `--timeout` are set and the deadline expires before `--limit` events arrive, `tail` exits `3` with error code `timeout`.

## Rejections

- Invalid flag values (`--server`, `--project`, `--type`, `--since`, `--until`, `--after-seq`, `--before-seq`, `--order`, `--limit`, `--cursor`, `--timeout`), too many filter values, conflicting combinations (`--project` with `--all-projects`, `--after-seq` with `--before-seq`, `--after-seq` with `--order desc`, `--before-seq` with `--order asc`, `--since` after `--until`, `--cursor` with `--since`), duplicate once-only flags, or unexpected positional arguments exit `2` (`usage`).
- Omitting both `--project` and `--all-projects` in an unbound checkout exits `1` (`not_configured`).
- Servers below Protocol 11 exit `1` (`protocol_incompatible`); unreachable servers or authorization errors exit `1` with the corresponding classified code.
