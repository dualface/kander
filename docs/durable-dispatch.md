# Durable Dispatch Protocol

A dispatch proposal, a prepared dispatch and an executor's acceptance are separate records. Track the proposal by request ID and the business round by task and dispatch ID.

---

## 1. Dispatch Lifecycle & State Machine

In v2 a dispatch sent by `notify` or a non-holder's `dispatch prepare` creates a collaboration request bound to the current generation and card revision. Inspect it with `kander request show <task-id> <request-id>`. A worker reservation, terminal echo or acknowledgement of the request file grants no authority to change the card.

```text
notify --kind fix|sync|wrap-up   /   dispatch prepare (non-holder)
    -> request (open)
    -> dispatch prepare (holder)
    -> request (accepted) + dispatch (prepared)
    -> move <task-id> working --dispatch-id <id> --execution-epoch <epoch>
    -> dispatch (accepted)
    -> move <task-id> review|done --delivery-commit <sha> ...
    -> dispatch (completed)
```

The holder can prepare a dispatch directly. If a proposal exists, the holder must supply its exact material and the service checks generation, card revision and the acceptance window. Preparation persists the intent in `dispatches/<id>/intent.json` and assigns an execution epoch. A recorded delivery attempt can leave the dispatch in `delivery-unknown`. Inspect it with `kander dispatch show <task-id> <id>` before retrying. The request can already be `accepted` while the dispatch is still `prepared`. Moving the card to `working` with the dispatch ID and execution epoch records business acceptance. When `move done` releases the claim, the service also settles the matching proposal for that generation as `done` in the same transaction.

---

## Execution Cycle, Round Chain, and Settlement

A new dispatch record (schema 2) carries two fields the producer computes. `cycle` is the card's execution cycle at preparation. `previous_dispatch_id` names the previous dispatch of the card, empty for the first one. The release of a dispatch has the same `cycle`.

Accepting, completing, ending and settling a dispatch, and rotating its epoch, all require `cycle` to equal the current execution cycle. A mismatch fails with an error that says the cycle changed. A schema 1 record has no `cycle` and stays usable, so a dispatch in flight across an upgrade does not get stuck. Its place in the chain comes from the card revisions of its receipts. Epoch cannot order rounds, because a release resets it. When the receipts do not fix the order, the coordinator reports an error and does not guess.

A schema 1 round with no receipt has no `Accepted`, `Completed` or `Release` record. An old binary left such a round when it cancelled a round and a later round replaced it, so the round can sit anywhere in the chain. Its `Input.CreatedAt` places it: a silent round comes after every receipted round created before it. The order stays `legacy dispatch order unknown` in these cases:

- `Input.CreatedAt` of a silent round is missing.
- `Input.CreatedAt` of a silent round equals the time of an adjacent round.
- The creation times disagree with the order of the receipts, so the time of a silent round cannot be trusted.

Two receipted rounds with one creation time stay valid, because their receipts order them.

`kander dispatch settle <task-id> <dispatch-id> <revision>` ends the binding of a completed round of the current cycle. It writes the immutable `dispatches/<id>/settlement.json` and clears `DISPATCH_ID` and `EXECUTION_EPOCH`. The dispatch stays completed and keeps its delivery commit. A settlement counts as a release for a reclaim. `kander move` into `archived/` or `trash/` settles a completed binding in its own transaction.

`dispatch fail|cancel` on an accepted round requires `--decision`, because the executor may still be running.

## 2. Dispatch Kinds & Evidence Bindings

Every dispatch must declare a `kind` and attach semantic evidence:

```sh
# Send a fix dispatch (--evidence-file and --message-file also accept - for stdin, at most one - per call)
kander notify <task-id> --kind fix --base <40-char-SHA> \
  --evidence-file <evidence.json> --message-file <UTF8-message>

# Resume an unaccepted dispatch
kander resume <task-id> --dispatch-id <id> --message-file <UTF8-message>

# Inspect dispatch status or JSON input schemas (board-free)
kander dispatch show <task-id> <id>
kander notify --schema
kander resume --schema
kander dispatch prepare --schema
kander dispatch authorize-wrap-up --schema
```

(`kander dispatch prepare`, `kander dispatch authorize-wrap-up`, `kander update --file` / `--contract-decision-file`, `kander notify`, and `kander resume` all support `-` to read bounded input from `stdin`, at most one `-` per invocation.)

| Kind | Target Transition | Required Evidence Binding |
|---|---|---|
| `fix` | `working` $\to$ `review` | Binds batch ID, finding IDs, and prior author disposition records. |
| `sync` | `working` $\to$ `review` | Used for branch/rebase synchronization. Does not accept review finding bindings. An accepted sync round still authorizes the current `OWNER` to append author records with the `authorization` of that round. The owner uses this to correct records whose `fix_commit` a rebase rewrote, and a round for corrections only needs no rebase ([Review Disposition](review-disposition.md#fix-commits-must-stay-in-the-batch-history)). |
| `wrap-up` | `working` $\to$ `done` | Binds closed review target SHA, Git integration commit, and integration target ref. |

The evidence shape follows the kind: `fix` carries only a fix binding, `wrap-up` only a wrap-up binding, and `sync` carries no evidence. `kander notify` (also for a resume that only queues) and a non-holder `kander dispatch prepare` check the shape before they send a new proposal, and a `kander resume` that starts a new round checks it before the handoff; each of them refuses a mismatch with exit status 1 and `board.dispatch_evidence_invalid`. The holder's `prepare` checks it again.

A non-holder's `dispatch prepare` saves the proposal before sending it. Retry an interrupted command with its original intent file. Even if output failed after the server accepted the proposal, an intent without a dispatch ID recovers the generated ID from its local receipt. Supply a new dispatch ID to start a separate round. After a definite refusal that created no proposal, the same client can correct the evidence under the same dispatch ID. It saves a separate operation key for the corrected request.

If the outcome remains uncertain, keep the original file unchanged. A pending proposal with an explicit ID refuses different input under that ID. During receipt recovery the client checks the sender, task, generation, revision, kind, message, acceptance window and dispatch contents against the saved request. Conflicting facts for the same request leave the receipt pending. A recovered proposal still needs the holder's acceptance.

---

## 3. `fix` Review Evidence Binding

Fix dispatches enforce that the executor receives exact, structured review findings. `base` must equal the current batch target. A referenced run may sit at `base` or at an earlier target on the batch's recorded advance chain, so a batch advanced before a fix round ended can still dispatch that round:

```json
{
  "fix": {
    "batch_id": "batch-one",
    "findings": [
      {
        "run_id": "pm-round-two",
        "finding_id": "PM-02",
        "previous_run_id": "pm-round-one"
      }
    ],
    "authors": [
      {
        "finding": {"run_id": "pm-round-one", "finding_id": "PM-01"},
        "record_id": "author-one",
        "author": "codex",
        "artifact": {
          "task_id": "20260908-example-task",
          "path": "reviews/pm-round-one/dispositions/author-one.json"
        }
      }
    ]
  }
}
```

- **Lineage Verification**: The system verifies that `findings` exist in the specified batch and are assigned to the target task.
- **Idempotency**: Retrying with the same `dispatch_id` inherits the existing bindings. Modifying bindings under the same ID triggers a conflict error.
- **Superseded Rounds**: A fix dispatch rejects a run that already has a successor run (`superseded review round`), so the dispatch carries only the findings of the current round. This is not a path for correcting author records whose `fix_commit` a rebase rewrote. That correction travels in a `sync` dispatch (see [Dispatch Kinds](#2-dispatch-kinds--evidence-bindings) and [Review Disposition](review-disposition.md#fix-commits-must-stay-in-the-batch-history)).
- **Check at creation**: A client that does not hold the task sends `kander notify --kind fix` (or `kander dispatch prepare`) as a proposal. Before it sends a new proposal, that client checks the evidence shape (section 2); a mismatch exits 1 with `board.dispatch_evidence_invalid`, and no request was sent, so this refusal does not use the dispatch ID. When the server creates a new fix proposal, it runs the check on the evidence once, before it writes anything. A proposal whose evidence fails creates no request, and the command fails with every problem of the evidence at once, one line each, so the sender corrects the evidence in one round. The order is fixed: the batch, then each finding in the order given, then the author references in the order given, then the author originals that are missing, by finding run, finding and record. A line that belongs to a finding starts with `<run_id>/<finding_id>`, names the field, and gives the provided and the expected value. Each missing author original is one line with `finding.run_id`, `finding.finding_id`, `record_id`, `author` and `artifact.path`; this includes the originals of the earlier rounds of the lineage. A failed finding leaves the author originals uncompared, and one line says so. The lines carry only identifiers, commits, task IDs, author names and card-relative paths, never the text, the evidence or the basis of a finding. A refusal is `board.dispatch_evidence_invalid` (`board_rejected`, HTTP 422). Its last line is the next step. For `kander notify`, correct the evidence file and run it again without `--dispatch-id`, or with a new dispatch ID: an ID the server refused on this semantic check keeps a stored refusal, and changed evidence under it is an `idempotency_mismatch`. For `kander dispatch prepare` of a non-holder, correct the intent file, update or remove its `created_at` and `confirm_by`, and run it again; the dispatch ID may be reused, because the refusal created nothing. An ID that already identifies a proposal returns that proposal and is not checked again.
- **Check at preparation**: The holder's `dispatch prepare` runs the same check with the same list of problems and without the next step. A change after the proposal was created, such as a later run, an advanced batch, or a new disposition on a working card, is refused there. The check at creation is no guarantee for the later check.

---

## 4. `wrap-up` Integration Binding & Wrap-up-on-Behalf

### Standard Wrap-up

This is the legacy local-board form, kept for storage compatibility; every v2 client, including one on the default loopback server, uses the distributed form below. Binds the closed review final commit with the commit integrated into the mainline branch. `git.branch_mode` of the checkout at `cwd` (its project overlay included) selects the mainline branch: `develop` for `main-develop` (the default), `main` for `main-only`. `target_ref` must be `refs/heads/<mainline>` or `refs/remotes/origin/<mainline>`; the example uses `main-develop`. For an explicit `INTEGRATION_TARGET`, the legacy verifier instead requires and resolves the exact `refs/heads/<target>` or `refs/remotes/origin/<target>` named in the evidence. In `main-develop` mode it rejects an explicit `main`.

```json
{
  "wrap_up": {
    "git": {
      "cwd": "/absolute/worktree",
      "source_commit": "<40-character-final-reviewed-SHA>",
      "target_commit": "<40-character-integrated-develop-SHA>",
      "target_ref": "refs/remotes/origin/develop",
      "author": "coordinator",
      "basis": "user confirmed push and local sync"
    }
  }
}
```

The system verifies:
1. `source_commit` equals the sealed review plan's final target commit.
2. `source_commit` is an ancestor of `target_commit`.
3. `target_commit` is contained within `target_ref`.

### Preflight for a Group Candidate

Before publishing a locally prepared group candidate, pass a `check-integration` request to `kander dispatch prepare`. The v2 client reads the card and closed review range from the service, including a closed all-N/A batch, and checks Git in the named checkout. A rewritten range must reproduce the closed patch. The observed target tip must be an ancestor of the candidate. Preflight has no write effects. After publication, wrap-up verifies containment in the opposite direction, using the published receipt on the distributed path. See the [dispatch contract](../rules/snippets/commands/dispatch.md) for the JSON format.

### Distributed Wrap-up

In distributed mode, which every v2 client uses (an omitted `server.url` selects the default loopback server), the evidence names the published final integration. Copy it from `kander coordinator integration-show <target-ref>`: `id` → `integration_id`, `request.execution_id` → `integration_execution`, `generation` → `integration_generation`, `request.commit` → `source_commit`, `observed_target` → `target_commit`, `request.target_ref` → `target_ref`. The client stores `cwd` as `project:<id>`. When the card declares `INTEGRATION_TARGET`, the receipt must name `refs/heads/<target>`.

```json
{
  "wrap_up": {
    "git": {
      "integration_id": "i-<64-hex>",
      "integration_execution": "<request.execution_id>",
      "integration_generation": 3,
      "source_commit": "<request.commit>",
      "target_commit": "<observed_target>",
      "target_ref": "refs/heads/develop",
      "author": "coordinator",
      "basis": "published final integration receipt"
    }
  }
}
```

A missing identity field fails before any request or dispatch is created and names the field; a differing value names the receipt value. Completion is verified in the client: in the recorded worktree, or after cleanup in the current checkout of the same project. The `refs/heads/kander/<project>/...` evidence refs are never deleted with task branches; Kander deletes them in the completion cleanup once the card or its group is finished. See [Distributed Git integration](distributed-integration.md).

### Wrap-up on Behalf (Executor Exit Exception)

When an agent process terminates before wrapping up, the coordinator can obtain a dedicated epoch:

```sh
kander dispatch authorize-wrap-up <request.json>
```

- **Verification**: Verifies that the agent process has actually stopped via a fresh process probe.
- **Scope Restriction**: The dedicated epoch permits **only** workspace cleanup and appending `## WRAP_UP_RECORDS`. Code modification or forging author dispositions is prohibited.

---

## 5. Executor Atomic Receipts

The executor acknowledges and completes dispatches via atomic receipt commands:

```sh
# 1. Acknowledge work
kander move <task-id> working --dispatch-id <id> --execution-epoch <epoch>

# 2. Update spec while preserving authorization
kander update <task-id> --document spec.md --file <file> \
  --expect-revision <rev> --dispatch-id <id> --execution-epoch <epoch>

# 3. Complete fix work
kander move <task-id> review --dispatch-id <id> --execution-epoch <epoch> \
  --delivery-commit <fix-sha> --disposition <relative-artifact-path>

# 4. Complete wrap-up: the source_commit of the wrap-up evidence
#    (intent.evidence.wrap_up.git.source_commit of `kander dispatch show`), no --disposition
kander move <task-id> done --result completed --dispatch-id <id> \
  --execution-epoch <epoch> --delivery-commit <wrap-up-evidence-source_commit>
```

- **Replay Safety**: If an acceptance command is retried, it returns `replayed: true` and the original receipt without incrementing the task revision.
- **Authorization Guard**: An old epoch or mismatched dispatch ID cannot commit state transitions.
