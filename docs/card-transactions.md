# Card Transactions, Controlled Updates, and Recovery

This document defines Kander's card storage model, file-level transaction protocol, lock ordering hierarchy, and crash-recovery guarantees.

The server stores each board in `<data>/projects/<ProjectDirName(project.name)>/board/`. Clients send edits to the bound service project. Paths below are relative to that project directory or its board as indicated.

Task identity is anchored on `task_id`; file paths are merely the runtime lookup result. The `internal/board` package relocates paths under lock and never uses cached paths for blind asynchronous writes.

---

## 1. Core Principles & Transaction Commands

All card modifications go through controlled CLI commands or the `board.WithTransaction` API:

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

1. **Card Identity**: Cards are stored as directory cards containing `spec.md` and optional attachments.
2. **Optimistic locking (CAS)** — `kander update` requires `--expect-revision`. For `kander move` the flag is optional and incompatible with `--owner`. Replaying a saved result leaves the revision unchanged.
3. **State Source of Truth**: State is solely determined by the card's residence directory (`backlog/`, `todo/`, `working/`, `review/`, `done/`, `archived/`, `trash/`).
4. **Contract Freeze**: Once the card first enters `todo`, task size, groups, and core contracts cannot be modified without an explicit `--contract-decision-file` revision record. The one exception: a `working` or `review` card may toggle line-start markers of top-level `ACCEPTANCE_CRITERIA` items between `- [ ]` and `- [x]` without a decision record. The transition table of `kander move`, this freeze, and the member exclusion of a move into `archived` or `trash` are decided by the generated `cardlifecycle` kernel, and the execution ledger's transitions by the `executionledger` kernel ([Formal verification](formal-verification.md#card-lifecycle-execution-ownership-and-server-claims-m1-m2)).
5. **Line Endings of the Body**: `kander update --document spec.md` replaces every CRLF with LF in the stored body and in the submission before it compares managed fields, managed sections, and the frozen contract. A difference in line endings alone is therefore never a change, and a real change is still refused. The accepted body is stored with the line ending of the card: CRLF when the stored body contains a CRLF, LF otherwise, so it never mixes the two. An LF submission to an LF card is stored byte for byte. Other documents and attachments keep their bytes.
6. **Archived Is Final**: `archived` has no outgoing transition. `Transaction.Put`, `PutBytes`, and `Relocate` reject a card whose committed state is `archived` (`board.archived_final`), so update, moves, review publication and interpretation, dispositions, dispatch records, and WINDOW/SESSION write-back all fail before staging anything. The move into `archived/` still sees the previous state. Server startup and in-process recovery replay unfinished records. Offline maintenance handles legacy card migration. An unreplayable record remains for the service operator to inspect. The archive cleanup of [Review evidence](review-evidence.md#pruning-on-archive) is the one exception: it deletes review copies under archived cards outside any card transaction, under the exclusive board lock, and never rewrites a card document.

When a card declares `DIFFICULTY`, `RISK` and `SCALE`, all three belong to the frozen contract. Once present, those lines cannot be removed. From `todo` onward a document update cannot lower a known assessment, even with a contract decision. Where difficulty and scale determine `SIZE`, Kander derives it during the update. Task lists show only explicit assessments. A legacy card can still use `SIZE` for routing.

A document PUT records its result under the request’s idempotency key. Retrying a successful PUT replays its original revision. Retrying a recorded revision conflict returns that conflict even if the expected revision now matches. Read the card again and use a fresh key for a revised edit.

---

## 2. Lock Hierarchy & Isolation

To prevent deadlocks across concurrent multi-task operations, locks must be acquired in a strict, deterministic sequence:

```text
1. board.lock          (Shared for reads/writes, Exclusive for new/move/recovery)
       |
       v
2. group locks         (Sorted lexicographically by group ID)
       |
       v
3. task locks          (Sorted lexicographically by task ID)
       |
       v
4. journal.lock        (Brief Exclusive lock: atomic pending->committed moves & cleanup)
```

### Control Files Layout (`board/.kander/`)

| Path | Purpose |
|---|---|
| `locks/board.lock` | Global board mutex (POSIX `flock` / Windows `LockFileEx`). |
| `locks/<task-id>.lock` | Stable inode/handle per task; readers share, writers are exclusive. |
| `locks/journal.lock` | Protects atomic write-ahead log operations and directory partitioning. |
| `versions/<task-id>.json` | Tracks `{revision, operation_id, contract_frozen}`. |
| `operations/pending/` | Holds durable pre-commit transaction records. |
| `operations/committed/` | Holds committed historical transaction records. |

---

## 3. Two-Phase Commit & Crash Recovery

Multi-file updates (e.g. updating task specs, moving state folders, writing review sidecars) are written via a Two-Phase Commit (2PC) write-ahead log.

```text
[1. Prepare Phase]
   Write operation JSON -> operations/pending/<operation-id>.json (phase: "prepared")
   FS sync (Atomic replacement via internal/fs)

[2. Apply Phase]
   Create attachment dirs -> Write files -> Relocate card directories -> Update versions

[3. Commit Phase]
   Under journal.lock:
   Rewrite marker to phase: "committed"
   Atomic rename: pending/<id>.json -> committed/<id>.json
```

### Interrupted Publication and Recovery

- A pending record in phase `"prepared"` blocks reads and writes in its scope with `board.transaction_pending`. Affected requests receive HTTP 503 `not_ready`. Readers never repair the journal.
- The server replays unfinished transactions before it reports ready at startup. A running server uses the index rebuild worker to replay them under the project lock and exclusive `board.lock`. Each replay attempt that finishes any prepared record clears the start caches, resets the event stream, and notifies hosts. Once no prepared records remain, the worker settles claims and extends active leases once for that recovery. It then reconciles the index.
- A pending record in phase `"committed"` is already applied. Recovery completes its rename into `committed/` without reapplying old disk images. In process, that progress also clears the start caches, resets events, and notifies hosts. A rename alone does not trigger claim settlement.
- Offline `kander server maintain --project NAME` also replays the journal. Normal writes and moves do not require it. The offline `--maintenance` option is for legacy card migration, including recovery of an interrupted card migration with active cards.
- If `server.log` reports a transaction that cannot be replayed (`board.transaction_conflict`), the service operator inspects the preserved evidence. The server does not finish that transaction on its own.

---

## 4. Journal Retention & Partition Migration

- **Committed Retention**: After each commit and recovery cycle, `kander` runs best-effort pruning under `journal.lock`. The constant `committedJournalRetention = 100` preserves the 100 most recent records (by modification time) to bound scan overhead.
- **Migration Protection**: Any record with an active `.kander/migrations/<operation-id>` staging directory is preserved regardless of the 100-record threshold.
- **Partition Layout**: Modern Kander partitions operations into `pending/` and `committed/`. Legacy flat `operations/<id>.json` layouts trigger a prompt to run `kander server maintain --project NAME --maintenance`.

---

## 5. Review & Durable Dispatch Extensions

1. **Review Artifacts**: The `Transaction.PutBytes` API stores binary attachments losslessly. In the recovery journal, non-UTF-8 files are encoded with `"binary": true` and base64 payloads.
2. **Durable Dispatch Authorization**: Updates originating from an active dispatch must supply `--dispatch-id` and `--execution-epoch`. Card updates validate both the operation revision and execution authorization before committing.

## 6. First Ledger Write on a Legacy Card

A legacy card is a card an old binary started: it has a schema 1 start attempt and no stored transition. Its current record is synthesized on every read. The first write turns that record into a stored record. These rules keep the card working afterwards:

- **Writers.** The first write can come from `RecordExecutionWindow`, `RecordExecutionSession`, `RecordExecutionProcess`, `stageWindowRestore`, `BeginTakeover`, a reclaim, or a coordinator reset.
- **Attempt originals are immutable.** `pending.json` and `result.json` of the attempt never change.
- **The record keeps the completion fact.** A synthesized record of a running attempt copies `FinishedRevision`, because the reader refuses a running record below its revision.
- **The record equals the card.** `OWNER`, `SESSION` and `WINDOW` come from the card.
- **An old takeover gets its own record.** `OWNER` is part of the identity the attempt originals fix, so a card whose `OWNER` differs from the attempt reads as a record with a derived ID. The first write stores that record, a `handed-off` original of the attempt, and one `handoff` link from the attempt to the record. The caller's own link follows it. A change of `SESSION` or `WINDOW` alone needs no new record.
- **The synthesized prefix is fixed.** Stored links are numbered after the prefix, so the prefix never depends on the current card. The attempts fix its length. Once a stored link exists, the links a claim or a reclaim adds read the card facts from the first stored link. For that reason the old takeover link is stored, never synthesized.
- **An old reclaim gets a marked link.** `kander move <id> working --owner <agent>` of 1.0.0, on a `review/` card no release preceded, wrote `OWNER`, `STARTED_AT` and a claim line, and no handoff. `SESSION` and `WINDOW` stayed. The prefix of such a card ends in a synthesized `reclaim` link to the cycle of the card, with `Unrecorded` set, and the current record is a `reclaim` record of that cycle. The card has no session of its own, and `kander resume --agent` replaces it. `OWNER` can stay the same.
- **When an old reclaim reads that way.** The attempts must leave a live record or a handoff, the cycle at the end of the prefix must differ, and the card must hold at least 2 claim lines. A cycle that changed without a second claim line stays off the chain. With a stored link, the cycle at the end of the prefix is `FromCycle` of the first stored link and the first link names the derived record, so the first write keeps the same prefix. The mark is never stored: `Unrecorded` has no JSON form, and a stored link cannot carry it.
- **Nothing is relaxed.** The reader still compares every stored record with its originals, so a stored record that lost `FinishedRevision` or changed `OWNER` stays damage.
