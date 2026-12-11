# kander move

Source: moved from `KANDER-KANBAN-RULES.md` "Command Contract"

## Purpose and users

Moves a card between states and records claims, results, and dispatch completions. Used by the executing agent (claim, `review`, `done`), the orchestrator (`todo`), and the card creator; a dispatched executing agent uses the ID/epoch-bound form from its dispatch prompt.

## Syntax

```text
kander move <task-id> <backlog|todo|working|review|done|archived|trash> [--owner <agent> [--decision <reference>]] [--result <result>] [--reason <reason> --decision <reference>] [--duplicate-of <task-id>] [--expect-revision <revision>] [--dispatch-id <id> --execution-epoch <epoch>] [--delivery-commit <full-SHA>] [--disposition <card-relative-path>]
```

## Arguments

- `task-id`, `state`: the card and its new state (`backlog`, `todo`, `working`, `review`, `done`, `archived`, `trash`).
- `--owner <agent>`: only with the target `working`: claim the card for this session; writes `OWNER` and `STARTED_AT`. A claim takes only `--decision`, which is required for a reclaim from `review/`; it refuses `--dispatch-id`, `--expect-revision`, `--result`, `--reason`, `--duplicate-of`, `--delivery-commit`, and `--disposition`.
- `--result <result>`: `completed` for `done/`; `cancelled`, `duplicate`, `wontfix`, or `completed` for `archived/`; `trashed` for `trash/`.
- `--reason <reason> --decision <reference>`: required for `archived/` and `trash/`; they record the user decision. `--decision` is free text that cites the user's decision: who decided, when, and the words. Kander stores it without checking it; it is not the ID of a `kander decision` record.
- `--duplicate-of <task-id>`: the replacement card for `--result duplicate`.
- `--expect-revision <revision>`: refuse the move unless the card revision from `kander show --json` still matches. Not with `--owner`.
- `--dispatch-id <id> --execution-epoch <epoch>`: the durable dispatch grant from the dispatch prompt (`snippets/commands/dispatch.md`).
- `--delivery-commit <full-SHA>`: the final delivery commit of a bound completion. In distributed mode it is also the delivery commit that a move into `review/` publishes; for a single card it is the closed review target `C`. A wrap-up completion instead passes the `source_commit` of its wrap-up evidence: `intent.evidence.wrap_up.git.source_commit` in the output of `kander dispatch show <task-id> <dispatch-id>` (it equals `intent.base`; in distributed mode it is readable once `kander dispatch prepare` ran), or `source_commit` in `kander show --document dispatches/<dispatch-id>/integration.json <task-id>`.
- `--disposition <card-relative-path>`: the disposition artifact of a bound fix or sync completion. A wrap-up completion takes none; `dispatches/<dispatch-id>/integration.json` is read-only evidence, not a disposition.

## Examples

```text
# Claim a card for this session
kander move 20261118-example-task working --owner claude

# Hand a finished group member to the orchestrator
kander move 20261118-example-task review

# Complete a card
kander move 20261118-example-task done --result completed

# Archive a card that the user cancelled
kander move 20261118-example-task archived --result cancelled --reason "Cancelled by the user" --decision "user 2026-11-19: cancel the card"
```

## Preconditions

- The transition exists in `KANDER-KANBAN-RULES.md` "State Model".
- Into `todo/`: the `todo` gate (`SELF_REVIEW:`, and `CARD_REVIEW:` when `snippets/card-assessment.md` requires it, complete contract sections, and values for `DIFFICULTY`, `RISK`, and `SCALE` on cards with the assessment lines).
- Into `done/`: the completion gates of `snippets/review-evidence-gate.md` "Review Evidence Completion Gate" and the `SUMMARY` or `report.md` written through `update` first. A card whose `STARTED_AT` is not before the residual ledger's activation also needs its completion record (`snippets/commands/residual.md`); otherwise the move fails with `board.residual_record_required`. The same move copies the card's selected review findings into the ledger.
- Into `archived/` or `trash/`: a result, a reason, and a decision reference. An `archived/` card is final: every later write fails.
- A card that carries a `DISPATCH_ID` accepts only the ID/epoch-bound form.
- From `review/` into `working/` without `--dispatch-id --execution-epoch`: a task group card with a proposal that the request kernel would still accept for `kander dispatch prepare` is refused (`snippets/commands/dispatch.md`); prepare the proposal first, or answer it `rejected`.

## Effects

- Moves the whole entry; the task ID never changes. Only `kander` moves cards: `mv`, `cp`, or a file manager is forbidden.
- Manual claiming writes `OWNER` and `STARTED_AT`; `start` and `resume` own `SESSION` and `WINDOW`; dispatch-back moves to `working/` keep the existing owner.
- Completion writes `RESULT` and `FINISHED_AT` in one transaction. A bound completion commits its receipt atomically with the move.
- A move into `archived/` or `trash/` of a card whose dispatch completed settles that binding in the same transaction (`snippets/commands/dispatch.md`).
- A claim, a reclaim, and a plain move from `todo/` to `working/` write the card's current execution record in the same transaction.
- In distributed mode a claim (`--owner`) sends the project policy revision and the local `git.branch_mode`. The first claim of a card outside a task group with no claim record yet also writes its branch snapshot (`snippets/commands/start.md` "Branch snapshot"); a reclaim keeps the existing one. When the policy changed since the client read it, such a first claim is refused with `policy_revision_stale` (HTTP 409) and nothing is written; the client reads the policy again and sends the claim once more with the same idempotency key, and a second refusal exits non-zero and names the server's revision and `kander policy show`.
- A move into `archived/` or `trash/` of a plan or task group member writes a member exclusion record in the same transaction. A move from `done/` into `archived/` writes none (`snippets/review-evidence-gate.md`).
- A move into `archived/` deletes the review evidence and control records that belong only to archived cards (`KANDER-KANBAN-RULES.md` "Archived Review Evidence").
- A move into `archived/` or `trash/` deletes no Git evidence ref. `kander gc` deletes these refs under its cleanup conditions (`snippets/commands/gc.md` "Evidence refs").
- In distributed mode with a registered remote, a move into `done/`, a replayed one included, then runs the completion cleanup of the Git evidence refs below `refs/heads/kander/<project-id>/` (`snippets/commands/dispatch.md` "Distributed wrap-up evidence"): a standalone card's at once, a task group's once the group is finished. A cleanup that fails prints a warning with the refs it kept and the reason on standard error; the card stays in `done/` and the output and exit code are unchanged.
- A move into `done/` without `--dispatch-id` that is not a replay then removes the card's task worktrees and local task branches (`snippets/commands/gc.md` "Automatic Removal") when the current directory is a checkout of the card's repository; elsewhere it says nothing and leaves them to the worker. The worktrees that stay because the command runs inside them or the executor is not seen stopped are one notice on standard error, as removed automatically once it stopped; every other entry that stays and every failure is its own notice. Standard output and the exit code are unchanged.

**Reclaiming**

Source: moved from `KANDER-KANBAN-RULES.md` "Claiming, Starting, and Coordination".

- Reclaiming: when a `review/` card's executor has stopped and the user explicitly authorizes a new owner, that agent runs `kander move <task-id> working --owner <agent> --decision <user-decision-reference>`. The move rejects a missing or blank `--decision`, and active dispatch bindings, including a completed dispatch that was neither released nor settled, still reject `--owner`. When `dispatch fail|cancel` released a binding in the current cycle, the move verifies the release. When `dispatch settle` ended a completed binding, the move verifies the settlement original. When the cycle never held a dispatch, no release exists and the move verifies that. In both cases it atomically records a protected `LIFECYCLE_DECISION` handoff binding the old cycle, new cycle, owner, decision reference, card revision, and the released dispatch (empty for a cycle that never held one), clears any stale `SESSION` and `WINDOW` from the card header, and records a `reclaim` (`running`) execution; other working moves reject `--decision`. Every claim rewrites `OWNER` and `STARTED_AT` and adds a fresh claim identity, so same-minute reclaims also change the review cycle. Rebind the existing plan with the complete `rebind_cycles` map from `review progress`; an existing coordinator checkpoint consumes the release and handoff evidence on reconciliation. A `working/` card is never reclaimed this way: use the authorized `resume --agent` takeover, which preserves the cycle and `STARTED_AT`. In distributed mode, reclaiming requires server protocol 7 (`POST /api/v1/projects/{project}/tasks/{task}/reclaim`); a protocol 7 client refuses to reclaim against an older server instead of falling back to `/takeover`.

- While the card's lease is valid, the service refuses a reclaim with `lease_active`; the worker of the holding host keeps renewing the lease after the executor stops. For an execution that a launcher started (`kander start`, a native continuation, or `kander resume --agent`), the host that holds it first confirms that the executor stopped and ends the lease with `kander resume <task-id> --release --decision <user-decision-reference>`; then the new owner reclaims. A lease that lapsed (its holder stopped renewing it for longer than the lease time) needs no release. For an execution claimed with `--owner` or reclaimed with `--owner --decision` (or a legacy launcherless takeover left by an earlier v2 client), a card outside a task group follows the four-step declared-stop release in `snippets/failure-recovery.md` "Failure Recovery", and a task group member follows the group-member entry in `snippets/failure-recovery.md` "Failure Recovery".

## Output

- `kander move` prints the new location after a successful move; when the move enters `done/`, `archived/`, or `trash/` (and is not a dispatch replay), it also prints the prefilled completion report template from `KANDER-REPORTING-RULES.md` on standard error.
- A bound move prints JSON with `dispatch` and `replayed`, with and without `--json`; start work only for `replayed=false`. With `--json` the completion report is the field `completion_report`.
- A move into `archived/` prints what cleanup removed and how much space it freed.
- When a move (not a dispatch replay) turns a GitHub issue's work set from not ready into ready and `issue.result_on_done` is not `off`, it prints a result handoff notice on standard error: the issue, the anchor card, the setting, and the `kander issue result ... --action inspect` command line. The session that ran the move follows `KANDER-ISSUE-RULES.md` "Completion Handoff". Standard output and the exit code are unchanged.
- With `--json`, a plain move is one object: `task_id`, `state`, `location`, `revision`, `replayed`, and `completion_report` (the completion report text, omitted when there is none). A claiming move (`--owner`) adds `generation` and `execution_id` and has no `replayed`. The result handoff notice is a notice with the code `issue_result_handoff`; the worker start failure is `worker_start_failed`.

## Rejections

- A request card entering `todo/` from `backlog/` is refused with `confirmation_required`. Only its submitter can admit it with `kander confirm`.
- A revision conflict: read and reconcile the current document before retrying.
- A missing gate record, an unknown state, a missing result or decision, or a plain move on a bound card.
- A wrap-up completion whose `--delivery-commit` is not the `source_commit` of its wrap-up evidence (`board.dispatch_evidence_invalid`; the message gives the expected `source_commit` and the value passed), or that carries `--disposition` (same code; the message says a wrap-up completion takes no `--disposition` and gives the `--delivery-commit` to use). Nothing is written; run the move again with `--delivery-commit <source_commit>` and no `--disposition`.
- A wrap-up of a group with a coordinator checkpoint whose Git facts fail verification, or with no checkout in reach that holds the target commit. Run the move from a checkout of the repository.
- A missing task ID or state, an option without a value, or an unknown option is a usage error. So are `--owner` with a target other than `working`, and `--owner` with `--dispatch-id`, `--expect-revision`, `--result`, `--reason`, `--duplicate-of`, `--delivery-commit`, or `--disposition`.
