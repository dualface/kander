# Card Transactions, Controlled Updates, and Recovery

This document defines Kander's card storage model, SQLite WAL transaction protocol, concurrency isolation, and crash-recovery guarantees.

The server stores each project's board and server control state in `<data>/projects/<dir>/project.sqlite`, where `dir` is the project's fixed directory name in `projects.json`; a rename does not change it. Clients send edits to the bound service project. Legacy v2-beta projects that still use the file `board/` layout are migrated automatically into `project.sqlite` when the online server starts (preserving `board.v2-legacy` as a backup); offline `kander server maintain --project NAME --maintenance` remains available as an optional manual command.

Task identity is anchored on `task_id`; the `tasks` row in `project.sqlite` is the authoritative state record. `internal/board` resolves tasks inside each SQLite transaction and never relies on stale cached state for asynchronous writes.

---

## 1. Core Principles & Transaction Commands

All card modifications go through controlled CLI commands or the `(*board.Store).Write` / `board.Tx` API:

```sh
# Inspection & Document updates
kander show --json <task-id>
kander update <task-id> --document spec.md --file <UTF8-input> --expect-revision <revision>
kander update <task-id> --document plan.md --file <UTF8-input> --expect-revision <revision>

# Lifecycle state transitions
kander move <task-id> working --owner <agent>
kander move <task-id> done --result completed
kander move <task-id> archived --result cancelled --reason <reason> --decision <decision-ref>
kander move <task-id> trash --result trashed --reason <reason> --decision <decision-ref>
```

### Invariants

1. **Card Identity**: Each card has one row in `tasks` plus its `spec.md` and optional attachments in `task_documents` (exported as a directory card by `kander server export`).
2. **Optimistic locking (CAS)** — `kander update` requires `--expect-revision`. For `kander move` the flag is optional and incompatible with `--owner`. Replaying a saved result leaves the revision unchanged.
3. **State Source of Truth**: State is solely determined by the `tasks.state` column (`backlog`, `todo`, `working`, `handed_off`, `review`, `done`, `archived`, `trash`). The ordering column `tasks.state_rank` is derived from the index of `state` in `board.States`; when opening an existing project store, Kander checks for mismatched rows and repairs `state_rank` in place without changing revisions, content, or schema version.
4. **Contract Freeze**: Once the card first enters `todo`, task size, handoff relations, and core contracts cannot be modified without an explicit `--contract-decision-file` revision record. The one exception: a `working` or `review` card may toggle line-start markers of top-level `ACCEPTANCE_CRITERIA` items between `- [ ]` and `- [x]` without a decision record. The transition table of `kander move`, this freeze, and the member exclusion of a move into `archived` or `trash` are decided by the generated `cardlifecycle` kernel, and the execution ledger's transitions by the `executionledger` kernel ([Formal verification](formal-verification.md#card-lifecycle-execution-ownership-and-server-claims-m1-m2)).
5. **Line Endings of the Body**: `kander update --document spec.md` replaces every CRLF with LF in the stored body and in the submission before it compares managed fields, managed sections, and the frozen contract. A difference in line endings alone is therefore never a change, and a real change is still refused. The accepted body is stored with the line ending of the card: CRLF when the stored body contains a CRLF, LF otherwise, so it never mixes the two. An LF submission to an LF card is stored byte for byte. Other documents and attachments keep their bytes.
6. **Archived Is Final**: `archived` has no outgoing transition. Card write operations reject a card whose committed state is `archived` (`board.archived_final`), so update, moves, review publication and interpretation, dispositions, and WINDOW/SESSION write-back all fail before mutating any row. The move into `archived` still sees the previous state. The archive cleanup of [Review evidence](review-evidence.md#pruning-on-archive) (`Tx.PruneArchived`) is the one exception: it deletes review copies under archived cards in a SQLite write transaction and never rewrites `spec.md`, `plan.md`, `report.md`, or other user attachments.

When a card declares `DIFFICULTY`, `RISK` and `SCALE`, all three belong to the frozen contract. Once present, those lines cannot be removed. From `todo` onward a document update cannot lower a known assessment, even with a contract decision. Where difficulty and scale determine `SIZE`, Kander derives it during the update. Task lists show only explicit assessments. A legacy card can still use `SIZE` for routing.

A document PUT records its result under the request’s idempotency key in `receipts` in the same SQLite write transaction. Retrying a successful PUT replays its original revision. Retrying a recorded revision conflict returns that conflict even if the expected revision now matches. Read the card again and use a fresh key for a revised edit.

---

## 2. SQLite Storage Layout & Isolation

Every project runs on one SQLite WAL database (`project.sqlite`, opened via `modernc.org/sqlite` with `journal_mode=WAL`, `synchronous=FULL`, `foreign_keys=ON`, and `busy_timeout=5000`). A single process opens each project store under the server's data-directory lock:

- **Readers (`Store.Read` / `ReadTx`)** run concurrently against a consistent WAL snapshot without blocking other readers or writers.
- **Writers (`Store.Write` / `Tx`)** serialize through `BEGIN IMMEDIATE` transactions (bounded by a Go write mutex per store), eliminating multi-file lock-ordering hierarchies and cross-file deadlock surfaces.

### Tables in `project.sqlite`

| Table | Purpose |
|---|---|
| `tasks` | Authoritative task rows (`task_id`, `state`, `revision`, `contract_frozen`, denormalized header/assessment/lifecycle columns). |
| `tasks_fts` | FTS5 trigram virtual table synchronized with `tasks` for fast substring title search. |
| `task_documents` | `spec.md`, `plan.md`, `report.md`, review copies, and binary attachments (`BLOB`). |
| `group_documents` | Internal control records, review evidence and read-only historical records |
| `claims`, `group_claims`, `start_orders` | Task claims, retained historical group leases (read-only, inspected by `kander server retirement`), and authorized starts. |
| `receipts`, `roster_parts`, `import_records` | Idempotency receipts, liveness roster parts, and v1 import records. |
| `project_policy`, `project_policy_audit`, `binding_audit`, `rename_audit` | Project policy, audit trail, and the audit trails of repository rebinding and project renames. |
| `event_outbox`, `pending_control_events` | Transactional event outbox replayed into `<data>/events.sqlite` and control-event handoff rows. |
| `project_meta` | Schema version, residual activation marker, and project metadata. |

---

## 3. Atomic Transactions & Crash Recovery

Multi-table updates (updating `spec.md`, changing `tasks.state`, writing review sidecars, updating claims, recording idempotency receipts, and staging `event_outbox` rows) commit in one SQLite WAL transaction:

```text
[1. BEGIN IMMEDIATE]
   Acquire single-writer slot; read consistent rows and run generated decision kernels.

[2. Apply]
   Update tasks / task_documents / group_documents / claims / receipts / event_outbox.

[3. COMMIT]
   SQLite flushes the WAL frame atomically. On crash before COMMIT, SQLite rolls back
   the entire transaction automatically on next open.
```

### Crash Recovery & Event Outbox Replay

- **No half-committed multi-file state**: Because card state, documents, claims, receipts, and `event_outbox` rows share one SQLite transaction, a process crash never leaves an unapplied 2PC journal record (`board/.kander/operations/pending/` is retired).
- **Outbox replay**: After a crash between `project.sqlite` commit and appending to `<data>/events.sqlite`, server startup drains `event_outbox` into `<data>/events.sqlite` before accepting requests so subscribers never miss committed events.
- **Offline maintenance**: online server startup migrates legacy v2-beta `board/` projects automatically; running `kander server maintain --project NAME --maintenance` while the server is stopped remains an optional manual way to migrate a project into `project.sqlite` and verify schema/integrity (`kander server maintain --project NAME` checks an already-migrated project). Resetting the server-wide event store is a separate command without `--project`: `kander server maintain --maintenance --reset-events` (combining `--project` and `--reset-events` is rejected by the CLI).

---

## 4. WAL Checkpointing & Cleanup

- **WAL maintenance & GC**: `kander server gc` runs `Tx.CompactReviewRuns`, expired idempotency receipt cleanup, stale roster cleanup, and a SQLite `PRAGMA wal_checkpoint(TRUNCATE)` on `project.sqlite` to bound WAL growth. Archive pruning (`Tx.PruneArchived`) runs inside the archive move's own SQLite write transaction and during project startup/recovery, not as part of `kander server gc`.
- **No separate sidecar index**: `tasks` and `tasks_fts` live in `project.sqlite` and update in the same transaction as every card write, so there is no asynchronous index rebuild lag.

---

## 5. Review artifacts

**Review Artifacts**: `Tx.PutDocument` / `Tx.PutGroupDocument` store binary attachments losslessly as `BLOB` values without base64 journal encoding.

## 6. First Ledger Write on a Legacy Card

A legacy card is a card an old binary started: it has a schema 1 start attempt and no stored transition. Its current record is synthesized on every read. The first write turns that record into a stored record. These rules keep the card working afterwards:

- **Writers.** The first write can come from `RecordExecutionWindowEntry`, `RecordExecutionSessionEntry`, `BeginTakeoverEntry`, internal `stageWindowRestore`, or a reclaim (`RecordExecutionProcess` exists only as a test-compatibility helper).
- **Attempt originals are immutable.** `pending.json` and `result.json` of the attempt never change.
- **The record keeps the completion fact.** A synthesized record of a running attempt copies `FinishedRevision`, because the reader refuses a running record below its revision.
- **The record equals the card.** `OWNER`, `SESSION` and `WINDOW` come from the card.
- **An old takeover gets its own record.** `OWNER` is part of the identity the attempt originals fix, so a card whose `OWNER` differs from the attempt reads as a record with a derived ID. The first write stores that record, a `handed-off` original of the attempt, and one `handoff` link from the attempt to the record. The caller's own link follows it. A change of `SESSION` or `WINDOW` alone needs no new record.
- **The synthesized prefix is fixed.** Stored links are numbered after the prefix, so the prefix never depends on the current card. The attempts fix its length. Once a stored link exists, the links a claim or a reclaim adds read the card facts from the first stored link. For that reason the old takeover link is stored, never synthesized.
- **An old reclaim gets a marked link.** `kander move <id> working --owner <agent>` of 1.0.0, on a `review/` card no release preceded, wrote `OWNER`, `STARTED_AT` and a claim line, and no handoff. `SESSION` and `WINDOW` stayed. The prefix of such a card ends in a synthesized `reclaim` link to the cycle of the card, with `Unrecorded` set, and the current record is a `reclaim` record of that cycle. The card has no session of its own, and `kander resume --agent` replaces it. `OWNER` can stay the same.
- **When an old reclaim reads that way.** The attempts must leave a live record or a handoff, the cycle at the end of the prefix must differ, and the card must hold at least 2 claim lines. A cycle that changed without a second claim line stays off the chain. With a stored link, the cycle at the end of the prefix is `FromCycle` of the first stored link and the first link names the derived record, so the first write keeps the same prefix. The mark is never stored: `Unrecorded` has no JSON form, and a stored link cannot carry it.
- **Nothing is relaxed.** The reader still compares every stored record with its originals, so a stored record that lost `FinishedRevision` or changed `OWNER` stays damage.
