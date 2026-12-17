# kander dispatch

Source: moved from `KANDER-KANBAN-RULES.md` "Command Contract" ("Durable Dispatch")

## Purpose and users

Inspects and ends durable dispatches: the receipts behind `notify` and `resume` rounds. Used by the orchestrator to reconcile uncertainty (`show`), to prepare an explicit intent or check a Git integration candidate (`prepare`), to obtain the on-behalf wrap-up grant (`authorize-wrap-up`), to record a terminal decision (`fail`, `cancel`), and to give a completed binding a direct exit (`settle`). Executing agents consume dispatches through the ID/epoch-bound forms of `move` and `update`.

## Syntax

```text
kander dispatch prepare <absolute-UTF8-intent.json>
kander dispatch authorize-wrap-up <absolute-UTF8-request.json>
kander dispatch show <task-id> <dispatch-id>
kander dispatch fail|cancel <task-id> <dispatch-id> <dispatch-revision> <reason> [--decision <reference>]
kander dispatch settle <task-id> <dispatch-id> <dispatch-revision>
kander dispatch <prepare|authorize-wrap-up> --schema
```

## Arguments

- `prepare <absolute-UTF8-intent.json>`: create an intent without sending, or check a candidate with the read-only `kind: check-integration` input below. Accepts `-` to read from standard input (at most 1 MiB). Use `notify` for a wrap-up dispatch.
- `authorize-wrap-up <absolute-UTF8-request.json>`: the on-behalf wrap-up grant. Accepts `-` to read from standard input (at most 1 MiB).
- `show <task-id> <dispatch-id>`: print the dispatch and its receipts.
- `fail|cancel <task-id> <dispatch-id> <dispatch-revision> <reason> [--decision <reference>]`: record the terminal decision and release the binding. An accepted round requires `--decision`. `--decision <reference>` is free text that cites the user's decision: who decided, when, and the words. Kander stores it without checking it; it is not the ID of a `kander decision` record.
- `settle <task-id> <dispatch-id> <dispatch-revision>`: end the binding of a completed round of the current execution cycle.
- `--schema`: print the JSON input schema of `prepare` or `authorize-wrap-up` without requiring a project binding; mutually exclusive with positional arguments and other flags.

## Examples

```text
# Create an intent without sending it
kander dispatch prepare /tmp/intent.json

# Check a locally prepared Git integration candidate
kander dispatch prepare /tmp/integration-preflight.json

# Obtain the wrap-up grant on behalf of a member
kander dispatch authorize-wrap-up /tmp/request.json

# Print a dispatch and its receipts
kander dispatch show 20261118-example-task dispatch-1

# Record that a dispatch failed
kander dispatch fail 20261118-example-task dispatch-1 3 "The agent stopped"

# Cancel an accepted dispatch after a user decision
kander dispatch cancel 20261118-example-task dispatch-1 3 "Replaced by a new round" --decision "user 2026-11-19: replace this round"

# End the binding of a completed round
kander dispatch settle 20261118-example-task dispatch-1 3
```

## Preconditions

- The configured server project. The rules of the "Durable Dispatch" section below.

## Effects

**Durable Dispatch**

- This section takes precedence over the legacy notification clauses. A `review/` card that belongs to a task group or already carries a `DISPATCH_ID` takes durable dispatch only: without a dispatch option `notify` and `resume` refuse it and the error gives the `--kind` usage. Explicit `--kind fix|sync|wrap-up`, `--dispatch-id`, `--base <full-SHA>`, or `--evidence-file` selects durable dispatch, also for `working/` cards and non-group cards. Without any of these, a message to a `working/` card is an unbound legacy message. With an option but no `--kind`, the kind is fix; select wrap-up explicitly for post-integration completion. A new request without base uses the current directory's Git HEAD.
- While a task group card in `review/` has a proposal that the request kernel would still accept for `kander dispatch prepare` (open or accepted for the current generation and card version, acceptance window not elapsed, no dispatch record of the card yet), `kander move <task-id> working` without `--dispatch-id --execution-epoch` is refused (`evidence_incomplete`) and the error names the request; the holder first runs `kander dispatch prepare` for it, or answers it with `kander request answer <task-id> <request-id> rejected`.
- `notify` and `resume` accept these flags. A generated ID is printed before any send when omitted; record it and reuse it on retry. The same ID must retain task, message, kind, baseline, and references; preparation is idempotent and changed inputs conflict. Retries reuse the original baseline and deadline.
- When `dispatch prepare` proposes work to another holder, retry the original input on the same client after a lost response or output failure. The private receipt lets the client recover the generated dispatch ID before filling in defaults. A pending proposal with an explicit ID rejects changed input. After a definite refusal that created no proposal, corrected input under that ID gets a new operation key. An existing proposal still has to match.
- An explicit UTF-8 intent for `dispatch prepare` contains `dispatch_id` (optional), `task_id`, `kind`, `message`, `base`, optional `references` (task ID plus card-relative `path`), `created_at`, and `confirm_by`. The default acceptance deadline is 120 seconds after creation (new notify/resume requests use their timeout); it never resets on restart or retry and is not a work-completion deadline. A round that expired with no receipt has no renewal: a retry reports the pending or conflict result, and the only way out is `dispatch fail|cancel`, then a new ID. In server mode only the live holder can run `dispatch fail|cancel`; anyone else gets `only the live holder may produce dispatch records`. The terminal command releases the card's binding and so changes the card revision; a proposal created before it then fails `dispatch prepare` with `dispatch proposal names another card version`. Create the proposal with the new ID only after the old round is `failed` or `cancelled`, from the current card revision (`snippets/orchestrate-start.md` "Durable Coordinator Recovery").
- New fix intents require `evidence.fix`: a batch ID, nonempty run/finding references with exact `previous_run_id`, and references to all existing author originals on those findings with their lineage (author, run/finding ID, record ID, task ID, card-relative path). A disposition not yet written is not required. The current batch target must match base. A reference may name a run at base or at an earlier target on the batch's advance chain (the recorded `previous_target`/`target` links from the initial target to the current target); the check reads batch records only, never Git. The assignment must include the task, and all published originals must verify; superseded rounds, missing or foreign findings, and incomplete publication reject before sending. Legacy prose uses only the review producer's explicit mapping. A refusal lists every problem of the evidence at once, one line each, never only the first: a line of a finding starts with `<run_id>/<finding_id>`, names the field, and gives the provided and the expected value, and every missing author original is its own line with `finding.run_id`, `finding.finding_id`, `record_id`, `author` and `artifact.path`, the originals of earlier rounds on the lineage and superseded records included. The lines carry identifiers, commits, task IDs, author names and card-relative paths, never finding text, evidence or a basis.
- Pass bindings with `--evidence-file <JSON>` to notify/resume, or as `evidence` in `dispatch prepare`. Same-ID retries retain the frozen binding (omit the evidence file); later author records never rewrite an earlier dispatch; generic `references` never substitute for evidence. Historical unbound intents stay readable but cannot be sent as new fix or wrap-up actions.
- Fix evidence file. The example is a second round: the finding comes from a run that has a predecessor, and `authors` holds the author original of the first round. Write it to a file and pass it as `--evidence-file`:

  ```json
  {
    "fix": {
      "batch_id": "20261118-example-group-b1",
      "findings": [
        {
          "run_id": "20261118-example-group-pmqa-2",
          "finding_id": "PMQA-02",
          "previous_run_id": "20261118-example-group-pmqa-1"
        }
      ],
      "authors": [
        {
          "finding": {
            "run_id": "20261118-example-group-pmqa-1",
            "finding_id": "PMQA-01"
          },
          "record_id": "author-1",
          "author": "claude",
          "artifact": {
            "task_id": "20261118-example-task",
            "path": "reviews/20261118-example-group-pmqa-1/dispositions/author-1.json"
          }
        }
      ]
    }
  }
  ```

  - The top level of the file is `{"fix": {...}}`. Decoding is strict: an unknown field (for example a `task_id` next to `finding` in an `authors` entry), a repeated key, or text after the object is refused.
  - `previous_run_id` goes in every finding. It must equal the value of that run's record, and a root run leaves it out. `section` may be left out; the server fills it in from the published report.
  - `authors` lists every author original that already exists on these findings and on their lineage, including the originals of earlier rounds. For such an original `finding.run_id` is the run of that round. Leave `authors` out while no original exists. `artifact.task_id` is the card the fix is for; `artifact.path` is `reviews/<run_id>/dispositions/<record_id>.json`.
  - `base` (`--base <full-SHA>`) must equal the current target of the batch. Without it the command takes the `HEAD` of the task worktree recorded in the local execution credential, when this machine holds the task, and otherwise the `HEAD` of the current directory. Pass it, so the value does not depend on where the command runs. The card must be a member of the batch and of every run, each finding must be assigned to it, and a run must have no successor that was not abandoned.
- Fix intent for `dispatch prepare`. It holds the fields of the intent bullet above; the `evidence` field is the object of the evidence file. `dispatch_id`, `references`, and `confirm_by` may be left out. Times are RFC 3339:

  ```json
  {
    "dispatch_id": "dispatch-2",
    "task_id": "20261118-example-task",
    "kind": "fix",
    "message": "Fix the findings of round two; PMQA-02 is must-fix",
    "base": "0123456789abcdef0123456789abcdef01234567",
    "evidence": {
      "fix": {
        "batch_id": "20261118-example-group-b1",
        "findings": [
          {
            "run_id": "20261118-example-group-pmqa-2",
            "finding_id": "PMQA-02",
            "previous_run_id": "20261118-example-group-pmqa-1"
          }
        ],
        "authors": [
          {
            "finding": {
              "run_id": "20261118-example-group-pmqa-1",
              "finding_id": "PMQA-01"
            },
            "record_id": "author-1",
            "author": "claude",
            "artifact": {
              "task_id": "20261118-example-task",
              "path": "reviews/20261118-example-group-pmqa-1/dispositions/author-1.json"
            }
          }
        ]
      }
    },
    "created_at": "2026-11-19T10:00:00Z",
    "confirm_by": "2026-11-19T10:02:00Z"
  }
  ```

  The problem list and the way to send again are under "Distributed authority"; the example does not repeat them.
- New wrap-up intents require `evidence.wrap_up.git` with absolute CWD, source_commit, target_commit, target_ref (`refs/heads/<integration target>` or `refs/remotes/origin/<integration target>`, using the card's `INTEGRATION_TARGET`, otherwise the mainline branch of the card's or its group's branch snapshot (`claim.branch_snapshot`), and only without a snapshot the mainline branch selected by `git.branch_mode` of the checkout at CWD), author, and basis.
  - The command binds the base of the first planned batch and the closed final target of the last batch (kept in sync by `review advance` and `--advance-file`, see `snippets/review-evidence-gate.md` "Review Evidence Completion Gate"). It verifies source and target ancestry into the selected mainline reference and rereads that ref.
  - `source_commit` must equal the dispatch base, so pass `--base <source_commit>` whenever it differs from the HEAD of the directory the command runs in. By default source equals that closed final target; include no additional unreviewed commits.
  - After an authorized rebase, supply `rebased_base`: the command verifies base ancestry and compares the complete patch of the recorded range with the rebased range, normalizing only blob hashes and hunk offsets. A different patch rejects, and the orchestrator stops and reports per `snippets/orchestrate-integrate.md` "Merge-Back and Cleanup Preconditions".
  - Fetch and integration authorization stay the orchestrator's duty; an asserted PR merge never substitutes for this evidence. Integration evidence is stored at the dispatch's card-relative `dispatches/<id>/integration.json`; complete with that source_commit.
- On-behalf wrap-up requires `dispatch authorize-wrap-up <request.json>` with task_id, dispatch_id, expected_revision (dispatch revision), author, and reason, plus a complete wrap-up `intent` with the same IDs when no intent exists. The command creates the intent first, reconciles receipts under the delivery lease, then requires a fresh identity-valid stopped observation; a missing SESSION, an ordinary nonzero return, unknown delivery, active executors, confirmation timeout, or lease expiry proves no exit. An optional `reclaim_decision` cites prior user authorization for a completed reclaim; it performs none and replaces no observation.
- The grant fences the old epoch and issues a wrap-up-only epoch with its own 120-second acceptance deadline; reconcile an existing grant instead of issuing another. Accept it through the ordinary atomic working receipt. It permits only previously authorized cleanup and append-only wrap-up records (WRAP_UP_RECORDS, or the immutable `wrap-up/<dispatch-id>-<epoch>.md` record): no code changes, launch or delivery, ordinary takeover upgrade, runtime identity writes, or original-author conclusions. It covers no `SUMMARY` or `report.md`, so write those before the grant. An expired grant has no renewal: end the round with `dispatch fail|cancel` and dispatch a new wrap-up.
- States are prepared, delivery-unknown, accepted, completed, failed, and cancelled. Delivery-unknown is persisted before the send or launch boundary; transport return values and marker echo never mean accepted. On an uncertain send failure, preserve the intent and payload and never immediately launch another executor.
- Query the same ID's receipt before retrying. Completed returns without sending. Accepted returns its receipt. A same-ID `notify` only returns the frozen request: it never probes, recovers, or restarts a session. After the executor stopped, the host that holds the execution runs plain `kander resume` (a native continuation; with a dispatch option, `--base` is omitted or equals the `HEAD` of the stopped execution's worktree), or, after a user decision, `resume --agent` takes over (`snippets/failure-recovery.md` "Failure Recovery"). Either handoff keeps an unfinished bound dispatch under a new epoch, recovering accepted work only with fresh stopped evidence, and settles a completed one. It supersedes old-generation proposals that no holder prepared, so a new round of the new generation uses a new dispatch ID; only the card's bound `DISPATCH_ID` is reused, and `resume` refuses an ID that already names a proposal. Unknown or missing identity never permits recovery. A known ready session can receive the same ID again, because acceptance is idempotent. Busy waits share the persisted deadline; expiry without a receipt is a nonzero pending result, not completion. A working executor may receive the message but accept it only after that deadline; the late acceptance is rejected and follows the same expiry handling.
- The executing agent first runs `kander move <task-id> working --dispatch-id <id> --execution-epoch <epoch>`; its JSON contains `dispatch` and `replayed`. Start work only for `replayed=false`; on replay or failure, report the receipt and never repeat work, even when the first round already returned to review before notify returned.
- A `sync` intent takes no evidence. An accepted `sync` round still authorizes the current `OWNER` to append author records with the `authorization` of that round. In server mode the holder that prepared the round is that owner, and the service checks the round and the credential for every record. The owner uses this to correct records after a rebase (`snippets/execute-group-member.md` "Author Records After a Rebase"), and a round for corrections only changes no code.
- Every bound author update carries the same ID/epoch and current expected revision; bound review disposition JSON also carries `authorization: {"dispatch_id":"...","epoch":1}`. Complete fix/sync with `move review`, carrying `--dispatch-id`, `--execution-epoch`, `--delivery-commit <final-full-SHA>`, and an applicable `--disposition <card-relative-artifact>`. Complete wrap-up with `move done --result completed`, carrying `--dispatch-id`, `--execution-epoch`, and `--delivery-commit <source_commit>` of the wrap-up evidence (`intent.evidence.wrap_up.git.source_commit` of `dispatch show`, equal to the dispatch base; `request.commit` under "Distributed wrap-up evidence"), never this card's own final commit, and no `--disposition`. Completion and its receipt commit atomically. Existing done/review evidence gates still apply, and a recorded SHA is not Git integration verification.
- Only one execution grant is active per card; a new intent replaces only a completed, failed, or cancelled one. Explicit `resume --agent` keeps the user-authorization requirement and rotates the epoch of an unfinished same-ID dispatch with its original payload and timestamps. A prepared or delivery-unknown takeover keeps the current deadline; an accepted takeover requires a stopped observation collected for this request, no older than 30 seconds, matching SESSION/WINDOW/OWNER/STARTED_AT and the card revision, and gets a new 120-second deadline. Old epochs cannot accept, update body or WINDOW, submit dispositions, or complete. No card lock spans an agent session.
- `dispatch fail|cancel` records the explicit terminal decision and releases the card's active `DISPATCH_ID`/`EXECUTION_EPOCH` binding in one transaction; `--decision <reference>` records the user decision in the immutable termination original. Ending an accepted round requires it, because the executor may still be running and the card stops fencing that executor. It does not move or cancel the task, grant takeover, or discard history. For a pre-upgrade failed or cancelled round that still owns the binding, repeat its matching terminal command with `--decision <reference>` to record only the release. A nonmatching terminal state, a completed round, or a binding owned by a newer dispatch rejects. A changed or expired intent requires explicit disposition before another ID; uncertainty alone is not cancellation authorization.
- `dispatch settle` is the direct exit of a completed binding, on a card in `working/` or `review/`. It writes the immutable `dispatches/<id>/settlement.json` original and clears `DISPATCH_ID`/`EXECUTION_EPOCH` in one transaction. The dispatch stays completed and keeps its delivery commit. After it the card moves normally: a `review/` card can return to its owner, reclaim, or `done/`, and the next dispatch names this one as its predecessor. `move archived` and `move trash` settle a completed binding in their own transaction.
- A new dispatch records the execution cycle it was prepared in (`cycle`) and the previous dispatch of the card (`previous_dispatch_id`). Accept, complete, end, settle, and takeover all require `cycle` to equal the card's current execution cycle; otherwise they fail and the error says the cycle changed. A dispatch record from before this field exists has no `cycle` and stays usable in every one of those commands.
- Ordinary unbound working messages and non-group legacy notifications create no receipt. Bound card writes cannot omit the execution grant. Dispatch originals and epoch receipts are producer-owned `dispatches/` attachments; guarantees cover controlled card operations, never exactly-once external side effects.

**Integration preflight**

`prepare` accepts a read-only request with `kind: check-integration`, the member's `task_id`, and `evidence.wrap_up.git`:

```json
{
  "kind": "check-integration",
  "task_id": "20261118-example-task",
  "evidence": {
    "wrap_up": {
      "git": {
        "cwd": "/absolute/integration-checkout",
        "source_commit": "<full SHA of the closed target or its replay>",
        "target_commit": "<full SHA of the candidate to publish>",
        "target_ref": "refs/remotes/origin/develop"
      }
    }
  }
}
```

- The client reads the member and the sealed, closed review range from the configured service, including all-N/A batches. Leave `review_base` and `review_target` out to use that range. If supplied, both must match their corresponding closed endpoints. There is no dispatch ID, message, base, claim, or integration receipt required.
- All Git objects must be available in the absolute checkout named by `cwd`. Use the exact local `refs/heads/<target>` or fetched `refs/remotes/origin/<target>`. Refresh the remote-tracking ref first when publishing remotely. The card's declared integration target takes precedence over the mainline branch, which is the branch snapshot's when the card or its group has one and the checkout's configured mainline otherwise. When history was rewritten, set `rebased_base` to the full SHA at the start of the replayed range. The checker compares that range's patch with the closed range's patch.
- Before publication, the observed target tip must be an ancestor of `target_commit`. Wrap-up after publication checks that the published candidate is contained in the target, using the distributed receipt when applicable. Preflight writes neither Git refs nor service state and creates no proposal or dispatch.

## Output

- A successful preflight prints one JSON object with `task_id`, `review_base`, `review_target`, `source_commit`, `target_commit`, `target_ref`, and `rebased_base` when supplied. A refusal prints no result object.

- One JSON object describing the dispatch and its receipts on standard output.
- With and without `--json` the object is the same. `--schema` prints the field table, or with `--json` `{schema_version, command, root_type, fields}`.

## Rejections

- A request whose dispatch revision is stale is refused as `board.dispatch_conflict` (`authorize-wrap-up` keeps `board.dispatch_evidence_invalid`, and a stale card revision that the service checks before `attempt` is `board.transaction_conflict`) with the revision of the request and the current revision of the dispatch (for `attempt` also the card revision of the request and the current one). When the revisions hold and the kernel refuses the request, the message gives the state of the dispatch, its execution epoch, and the dispatch and epoch the card binds; `authorize-wrap-up` with an empty `author` or `reason` says that both must be given instead. Read the round again with `kander dispatch show` and confirm that the decision still holds before the request is written again. No message writes an execution credential.
- A nonmatching terminal state, a completed round for `fail|cancel`, a round that did not complete for `settle`, a binding owned by a newer dispatch, a `wrap-up` intent passed to `prepare`, or malformed JSON.
- `prepare` of a new round on a card whose start attempt has not ended (current execution record `pending` or `unresolved`). A replay of an existing ID stays allowed.
- An accepted round ended without `--decision`, or a dispatch of another execution cycle.
- A missing subcommand, wrong argument count, an empty `--decision` value, or an unknown subcommand is a usage error.

## Distributed authority

In server mode every formal dispatch mutation carries the live task credential and its separate business epoch. Card changes, dispatch originals and exact operation receipts share one server transaction. `show` is a shared read. A foreign `prepare` creates a generation- and card-version-bound collaboration proposal containing the typed input; its output is a request with `status=open`, not a prepared dispatch. Inspect it with `kander request show <task-id> <request-id>`. The holder must still inspect evidence before preparing work. Before it creates a new proposal, the client checks that the intent's `evidence` matches its `kind`: `fix` needs `evidence.fix` and no `evidence.wrap_up`, `wrap-up` needs `evidence.wrap_up` and no `evidence.fix`, and `sync` carries no `evidence`. A mismatch exits 1 with `board.dispatch_evidence_invalid`; no proposal was created, so this refusal does not use the dispatch ID. A same-ID retry that returns the existing proposal is not checked. A `fix` or `sync` intent with a wrap-up binding may be refused first by the wrap-up integration check. For a `fix` input the server runs the check of `evidence.fix` before it creates that proposal. A failed check creates no proposal and fails the command with the problem list and a last line that says how to send again: after correcting the intent file, update or remove its `created_at` and `confirm_by` (a `confirm_by` that has passed makes the worker refuse the proposal) and run the command again; the same dispatch ID may be reused, because nothing was created. The same applies to `kander notify --kind fix`, except that it needs a new dispatch ID, or none: its refused ID keeps a stored refusal. A `notify` whose evidence does not match its kind is refused before it is sent and does not use the dispatch ID; only the server's semantic refusal keeps a stored refusal. The holder's own `prepare` runs the check again and lists the same problems without that last line, for state that changed after the proposal.

For a registered Git remote, working-to-review CLI and TUI moves publish the full delivery SHA to a generation-specific remote evidence ref, which never changes until completion cleanup or `kander gc` deletes it, and confirm that ref before the move. A missing commit, failed fetch, changed content revision or replaced execution blocks advancement. A task takeover must name its inspected dispatch context; a completed binding can settle atomically with the handoff, while retaining an unfinished binding grants no permission to repeat business effects. Lease loss alone never substitutes for the fresh stopped observation of accepted-round reauthorization.

**Distributed wrap-up evidence**

Wrap-up evidence names the published final integration by its portable receipt. `evidence.wrap_up.git` requires `integration_id`, `integration_execution`, `integration_generation`, `source_commit`, `target_commit`, `target_ref`, `author`, and `basis`. The client writes `cwd` as `project:<project-id>` and fills `dispatch_id`, `task_id`, the artifact reference, and the review range itself. Copy every value from the public receipt that `kander coordinator integration-show <target-ref>` prints:

| Evidence field | Receipt field |
| --- | --- |
| `integration_id` | `id` |
| `integration_execution` | `request.execution_id` |
| `integration_generation` | `generation` |
| `source_commit` | `request.commit` |
| `target_commit` | `observed_target` |
| `target_ref` | `request.target_ref` (a `refs/heads/...` name that matches the card's integration target when declared) |

```json
{
  "wrap_up": {
    "git": {
      "integration_id": "i-<64-hex receipt id>",
      "integration_execution": "<request.execution_id>",
      "integration_generation": 3,
      "source_commit": "<request.commit, the closed final review target>",
      "target_commit": "<observed_target>",
      "target_ref": "refs/heads/develop",
      "author": "coordinator",
      "basis": "published final integration receipt"
    }
  }
}
```

- Pass `--base <source_commit>` as for local evidence. The receipt must be `integrated`, `released`, with purpose `deliver`; `request.already_contained=true` is a valid receipt, as is any `request.containment` (`fast_forward`, `contained`, `via` including a merge the client generated, `replayed`); a receipt without `containment` is read through `already_contained`. Distributed evidence carries no `rebased_base`.
- A missing identity field fails before any request or dispatch is created, and the error names each missing field and this mapping. A value that differs from the receipt fails and names the receipt value. Neither is a statement that the integration itself is unresolved. A complete matching receipt is still verified in full: the service checks the immutable execution, its member generation and the closed review target, and the client fetches the integration source and delivery refs and rereads the actual remote target.
- Completion verification runs in the client, never in the service. It uses the recorded execution worktree, or, once cleanup removed it, the current directory when its origin or canonical local identity matches the project's registered repository. A clone of another project, or a checkout that cannot fetch the evidence, refuses completion. Run `move done` from a checkout of the project after cleanup; the epoch and holder checks are unchanged.
- For local-bound projects, all verification above uses the shared local repository without network Git operations; physical evidence is below `refs/kander/evidence/<project-id>/`. Kander alone deletes those refs, under the same cleanup scope and completion gates.
- Below `refs/heads/kander/<project-id>/` in the common remote there are only the evidence refs (task deliveries and baselines, and integration sources); task branches are below `refs/heads/kander-task/`. An evidence ref never changes, and completion, review, and coordinator verification fetch it until its card or group is finished. Kander then deletes it in the completion cleanup: for a standalone card right after `kander move <task-id> done`, every generation of the card and the source refs of its integrations; for a task group once every member is in `done/`, `archived/`, or `trash/` and every completed wrap-up has its wrap-up Git evidence record, after the `move done` or `kander coordinator reconcile` that makes this true, the refs of the `done/` members and the source refs of all the group's integrations. Task evidence refs of `archived/` and `trash/` standalone cards and terminated group members are deleted only by `kander gc`, after it confirms no retained worktree in this client home (see `snippets/commands/gc.md` "Evidence refs"); archive and trash moves and automatic completion cleanup leave those task refs. A failed cleanup only prints a warning; the card stays in `done/`. The agent's cleanup deletes task and group branches only; never delete or push a ref below `refs/heads/kander/` by hand.
- When a completing `move done` of a dispatch releases the claim, the service settles the collaboration request that proposed that dispatch for the same generation as `done` in the same transaction; the released holder does not answer it. An exact replay of that completed move settles such a request an earlier server left `accepted`; any other payload settles nothing.
