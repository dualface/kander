# kander move

## Purpose and users

Moves a card between states and records claims, delivery and completion. The creator admits the card and its executor publishes and completes it.

## Syntax

```text
kander move <task-id> <backlog|todo|working|review|done|archived|trash> [--owner <agent> [--decision <reference>]] [--result <result>] [--reason <reason> --decision <reference>] [--duplicate-of <task-id>] [--expect-revision <revision>] [--delivery-commit <full-SHA>]
```

## Arguments

- `task-id`, `state`: the card and its new state (`backlog`, `todo`, `working`, `review`, `done`, `archived`, `trash`).
- `--owner <agent>`: only with the target `working`: claim the card for this session; writes `OWNER` and `STARTED_AT`. Reclaiming from `review/` requires `--decision`.
- `--result <result>`: `completed` for `done/`; `cancelled`, `duplicate`, `wontfix`, or `completed` for `archived/`; `trashed` for `trash/`.
- `--reason <reason> --decision <reference>`: required for `archived/` and `trash/`; they record the user decision. `--decision` is free text that cites the user decision (`KANDER-AGENTS.md` "Rule Wording"): who decided, when, and the words, or the recorded Leader decision it rests on. Kander stores it without checking it, so never pass only the ID of a `kander decision` record.
- `--duplicate-of <task-id>`: the replacement card for `--result duplicate`.
- `--expect-revision <revision>`: refuse the move unless the card revision from `kander show --json` still matches. Not with `--owner`.
- `--delivery-commit <full-SHA>`: publish this reviewed commit when moving to `review`.

## Examples

```text
# Claim a card for this session
kander move 20261118-example-task working --owner claude

# Publish an approved delivery
kander move 20261118-example-task review --delivery-commit 0123456789abcdef0123456789abcdef01234567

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

## Effects

- Moves the whole card with its documents; the task ID never changes. Only `kander` moves cards.
- Completion writes `RESULT` and `FINISHED_AT` in one transaction.
- A claim, a reclaim, and a plain move from `todo/` to `working/` write the card's current execution record in the same transaction.
- A claim (`--owner`) sends the project policy revision and the local `git.branch_mode`. When the policy changed since the client read it, such a first claim is refused with `policy_revision_stale` (HTTP 409) and nothing is written; the client reads the policy again and sends the claim once more with the same idempotency key, and a second refusal exits non-zero and names the server's revision and `kander project policy show`.
- The first claim fixes the branch snapshot. Terminating an active plan member writes a member exclusion. A move from `done/` into `archived/` writes none (`snippets/review-evidence-gate.md`).
- A move into `archived/` deletes the review evidence and control records that belong only to archived cards (`snippets/review-evidence-gate.md` "Archived Review Evidence").
- A move into `archived/` or `trash/` deletes no Git evidence ref. `kander gc` deletes these refs under its cleanup conditions (`snippets/commands/gc.md` "Evidence refs").
- After completion, Kander cleans up the delivery evidence refs for the registered remote. A cleanup that fails prints a warning with the refs it kept and the reason on standard error; the card stays in `done/` and the output and exit code are unchanged.
- The executor's first successful move to `done/` can schedule automatic dismissal under the setting captured at launch. Finish checks and report as directed in the task file. See `snippets/commands/dismiss.md` "Automatic dismissal".
- After a successful move to `done/`, Kander attempts to remove the local task worktrees and branches under `snippets/commands/gc.md` "Automatic Removal". The worktrees that stay because the command runs inside them or the executor is not seen stopped are one notice on standard error, as removed automatically once it stopped; every other entry that stays and every failure is its own notice. Standard output and the exit code are unchanged.

**Reclaiming**

- Reclaiming: when a `review/` card's executor has stopped and a user decision names a new owner, that agent runs `kander move <task-id> working --owner <agent> --decision <user-decision-reference>`. Every claim rewrites `OWNER` and `STARTED_AT` and adds a fresh claim identity, so same-minute reclaims also change the review cycle. A `working/` card is never reclaimed this way: use the authorized `resume --agent` takeover, which preserves the cycle and `STARTED_AT`. Reclaiming requires server protocol 7 (`POST /api/v1/projects/{project}/tasks/{task}/reclaim`); a protocol 7 client refuses to reclaim against an older server instead of falling back to `/takeover`.

- While the card's lease is valid, the service refuses a reclaim with `lease_active`; the worker of the holding host keeps renewing the lease after the executor stops. For an execution that a launcher started (`kander start`, a native continuation, or `kander resume --agent`), the host that holds it first confirms that the executor stopped and ends the lease with `kander resume <task-id> --release --decision <user-decision-reference>`; then the new owner reclaims. A lease that lapsed (its holder stopped renewing it for longer than the lease time) needs no release.

## Output

- The command prints the new location. A terminal move also prints the prefilled completion report. With `--json` the completion report is the field `completion_report`.
- A move into `archived/` prints what cleanup removed and how much space it freed.
- When an issue becomes ready and `issue.result_on_done` is enabled, the command reports a result handoff on stderr. The session that ran the move follows `KANDER-ISSUE-RULES.md` "Completion Handoff". Standard output and the exit code are unchanged.
- With `--json`, a plain move is one object: `task_id`, `state`, `location`, `revision`, `replayed`, and `completion_report` (the completion report text, omitted when there is none). A claiming move (`--owner`) adds `generation` and `execution_id` and has no `replayed`. The result handoff notice is a notice with the code `issue_result_handoff`; the worker start failure is `worker_start_failed`.

## Rejections

- A request card entering `todo/` from `backlog/` is refused with `confirmation_required`. Only its submitter can admit it with `kander confirm`.
- Direct moves into `handed_off/` (`board.handoff_transition_required`), direct moves of a non-tail `HANDOFF_TO` card into `done/` (`board.handoff_non_tail_cannot_complete`), self-claiming (`--owner`) a shared `HANDOFF_TO` card (`launch.handoff_start_not_enabled`) or a retired legacy group card (`board.groups_retired`), or claiming a card with unmet `PREREQUISITES` are refused.
- A revision conflict: read and reconcile the current document before retrying.
- A missing gate record, unknown state or missing result or decision.
- A missing task ID or state, an option without a value, or an unknown option is a usage error.
