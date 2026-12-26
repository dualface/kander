# Historical coordination records

Coordinator execution was retired starting in protocol 17 (current builds use protocol 19), preserving settled execution history as read-only evidence for inspection. Current builds seal an unsealed registry automatically on startup, accept v1 board imports containing legacy task groups without blocking ordinary cards, and allow converting unfinished legacy group cards via `kander update` of `spec.md`; see [Retiring task groups and orchestration](group-retirement.md) for upgrade details and the optional offline retirement procedure. Use the [launch recovery guide](launch-and-delivery.md#resume) for a stopped task or [shared checkout recovery](handoff-contract.md) for an interrupted sequence.

## Execution Ledger and Chain Walk

Every change of `OWNER`, `SESSION`, `WINDOW` or the execution cycle writes a producer record in the transaction of the change. The records live in `group_documents` under the start control group `00000000-start-group`, beneath `<task-id>/`:

| Path | Content |
| --- | --- |
| `current.json` | The current execution record, schema 2. A replaceable pointer. |
| `<record-id>/pending.json`, `result.json` | Immutable originals, as for a start attempt. A `claim`, `reclaim`, or `recover` record has only `result.json`. |
| `<record-id>/unresolved.json`, `handed-off.json` | Immutable originals of those statuses. |
| `<record-id>/process.json` | The one-time process identity of a record. |
| `transitions/<seq>.json` | Immutable transition records. `seq` is gapless. |

A record has a `kind` (`start`, `claim`, `takeover`, `reclaim`, `recover`) and a `status` (`pending`, `running`, `unresolved`, `rolled-back`, `handed-off`). A transition has a `kind` (`start`, `confirm`, `rollback`, `unresolve`, `adopt`, `handoff`, `claim`, `reclaim`, `recover`, `session-repair`, `window-update`, `process-identity`), its from and to records, cycles, and the old and new `OWNER`, `SESSION` and `WINDOW`. `kander update` cannot reach these paths. The packages that launch and notify write the card fields only through the board entrances; see [Launch, delivery, and terminal cleanup](launch-and-delivery.md).

Validate every transition against the preceding link and check the final execution cycle, owner, session and window against the card. Read-only synthesis of legacy start attempts never grants current execution authority. The [first ledger write](card-transactions.md#6-first-ledger-write-on-a-legacy-card) preserves immutable originals and the prior revision floor.
