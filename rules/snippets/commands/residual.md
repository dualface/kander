# kander residual

## Purpose and users

Records, lists, and triages the unresolved items of the project's cards in one residual ledger. The executing agent records; a triage session proposes; the user or a Leader decides.

## Syntax

```text
kander residual record <task-id> (--file <JSON> | --none) [--dispatch-id <id> --execution-epoch <epoch>]
kander residual list [--state open|decided|all] [--task <task-id>] [--group <group-id>] [--category <category>]... [--source record|review] [--include-deferred]
kander residual show <item-id>
kander residual triage --file <JSON> (--proposal | --kind human | --kind leader --decision <reference>)
kander residual triage --accept-proposed (--kind human | --kind leader --decision <reference>) [--category <category>]... [--task <task-id>]
kander residual <record|triage> --schema
```

## Arguments

- `task-id`: the card.
- `--task`: only the items of this card.
- `item-id`: an item, `<task-id>.<number>` with at least three digits.
- `--file`: for `record`, a path to one UTF-8 JSON object `{"items": [...]}`; for `triage`, a path to a JSON array of triage records. Accepts `-` to read from standard input. At most 1 MiB, no unknown field. An item has `category`, `text`, and optional `impact`, `reason`, `evidence`, and `hint` (the executing agent's triage hint). A triage record has `item_id`, `state`, and optional `ref`, `reason`, and `evidence`.
- `--schema`: print the JSON input schema of `record` or `triage` without requiring a project binding; mutually exclusive with positional arguments and other flags.
- `--none`: record that the card has no unresolved items.
- `--dispatch-id`, `--execution-epoch`: required on a card that carries a `DISPATCH_ID`, as for `kander update`.
- `--state`: `open` (the default) lists items whose effective state is `open`; `decided` lists the others; `all` lists both.
- `--group`: the task group of the items.
- `--category`: repeatable. Completion records use `verification-gap`, `environment`, `known-defect`, `tradeoff`, `scope`, and `follow-up`. Review snapshots use `review-deferred`, `review-unverifiable`, `accepted-risk`, and `out-of-scope-finding`.
- `--source`: `record` for items of completion records, `review` for review snapshots.
- `--include-deferred`: also list `review-deferred` items, which `list` hides unless a `--category` names them.
- `--proposal`: write triage proposals (author kind `agent`).
- `--kind`: write triage decisions as `human` or `leader`. Required with `--accept-proposed`; it has no default.
- `--decision`: the decision reference a `leader` decision cites: who authorized it, when, and the words. Kander stores it without checking it.
- `--accept-proposed`: for every item whose latest proposal is newer than its latest decision, write a decision with the proposal's state, reference, and reason.

## Examples

```text
# Record the unresolved items of a card before it moves to done
kander residual record 20261118-example-task --file /tmp/residuals.json

# Record that a card has no unresolved items
kander residual record 20261118-example-task --none

# List the open items of the project
kander residual list

# Read one item with its triage records
kander residual show 20261118-example-task.001 --json

# Propose a state for items from a triage session
kander residual triage --file /tmp/triage.json --proposal

# Accept the pending proposals of one category
kander residual triage --accept-proposed --kind human --category environment
```

## Preconditions

- The project is bound to a server.
- `record` needs the card in `working/` or `review/` and the claim of the session that runs it, as `kander update` does.
- A triage session follows `snippets/residual-triage.md` before it writes. A session that is not a Leader writes only `--proposal`.

## Effects

- `record` writes the card's completion record. Outside a wrap-up grant it replaces the previous record: the replaced items stay readable through `show` and are marked superseded. Under a wrap-up grant the items are appended, and a card without a record gets one (`--none` appends nothing). The card revision does not change.
- Moving a card into `done/` copies the card's review findings whose latest disposition is `unverifiable`, `waived`, `deferred`, or `rejected` with `ground` `scope` into the ledger, once per task, run, and finding. A card started at or after the server first opened the project with the ledger needs its completion record before `done/` (`snippets/commands/move.md`).
- `triage` appends records; nothing is ever replaced. An item's effective state is the state of its latest `human` or `leader` record, `open` without one. Proposals never change it. States: `open`, `covered` (`ref`: an existing card), `batched` (`ref`: a label of lowercase letters, digits, and single hyphens, at most 64 characters), `no-action` (`reason` required), `carded` (`ref`: an existing card), and `duplicate` (`ref`: another item that was not replaced). `open` and `no-action` take no `ref`. Any state may follow any other.
- The ledger outlives the archive cleanup of review evidence.

## Output

- Without `--json`, `record` prints one line per current item (ID, category, first line of text) or a line saying the card has no unresolved items; `list` prints each card (ID, state, title) followed by its items (ID, category, effective state, first line of text) and a line for a pending proposal; `show` prints the item and its triage records in write order; `triage` prints one line per written record; `--schema` prints the field table.
- With `--json`, `record` prints `task_id` and `items`; `list` prints `items`, each item with `task_state`, `task_title`, `effective_state`, and when present `decision` and `proposal`; `show` prints `item` and `records`; `triage` prints `records`; `--schema` prints `{schema_version, command, root_type, fields}`. The Kander source repository lists the fields in `docs/json-output.md`, which is not installed with the rules.

## Rejections

- `record` on a card outside `working/` and `review/`, by a session without the card's claim, or with a missing or stale dispatch authorization on a bound card.
- An unknown category, a blank `text`, a field above its limit (`text` 4096 bytes, other fields 2048 bytes), a control character other than TAB and LF, more than 200 items, items together with `--none`, or an empty record without `--none`.
- A triage batch with an unknown or replaced item, an unknown state, a reference its state does not accept, `no-action` without a reason, more than 500 records, or a `leader` write without `--decision`. One bad record refuses the whole batch; a refused command changes nothing. `--accept-proposed` checks every pending proposal again under the same rules and refuses the whole batch when one no longer passes, for example a `duplicate` whose item a later completion record replaced.
- An attributed write whose configured hook cannot identify the caller fails with `attribution_required`.
