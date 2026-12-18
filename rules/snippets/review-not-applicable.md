# Completing Without Review

## Standalone Cards

Read this section when no review role applies to a standalone card. It replaces `snippets/commands/review.md` and the other review snippets. When `review skip` refuses, read `## Manual Path` below and "Rejections" in `snippets/commands/review.md`.

Run one command while the card is in `working/`:

```sh
kander review skip <absolute-CWD> <task-id> --reason "<reason and rule basis>" [--base <full-SHA>] [--requirement-decision <ROLE>=<decision-id>]...
```

- `review skip` creates the sealed all-N/A plan (`PMQA` and `Security` both `N/A: <reason>`), aggregates, and closes the batch in one command, with deterministic IDs so retrying after interruption is safe.
- **Base and target:** Uses the card's recorded start baseline automatically when present (omit `--base`, or pass the same SHA). When no baseline is recorded (claimed via `move ... working --owner`, or a project without a registered repository), pass `--base <full-SHA>` with the review base (`snippets/review-run.md` "Review Base"), a full SHA that is an ancestor of `HEAD`. `review skip` selects `base`/`HEAD` for a delivery (clean worktree required), `N/A`/`N/A` in a repository-bound project when `HEAD` equals the base or when CWD is not a Git worktree, and `HEAD`/`HEAD` (same-SHA no-delivery plan) in an unregistered-repository project when `--base` equals `HEAD`.
- When project policy marks a role `required`, record the decision with `kander decision record` first and pass `--requirement-decision <ROLE>=<decision-id>`.
- Afterwards, a card in a repository-bound project with a delivery (`target_commit` differs from `base`) follows `snippets/execute-single.md` "Distributed Mode" (`move review`, integrate, then `move done`); a card with `N/A` or a same-SHA no-delivery plan completes from `working/` with `move done`. Never treat an N/A closure as a semantic review PASS.

## Manual Path

Read this section only for a task group whose members need no review, or when `kander review skip` refuses (for example, an existing different plan). For the requests below it replaces `snippets/commands/review.md` and the other review snippets. When one of them refuses, read "Rejections" in that contract and `snippets/review-recovery.md`.

The minimal sequence is: `review plan` with one sealed batch from the review base to the final delivery commit naming every role `N/A: <reason and rule basis>`, then `review aggregate` for that batch, then `review close` binding its view hash, then `move done`. In a project bound to a repository (a common remote or a local binding), a plan whose target is a delivery commit different from its base first follows `snippets/execute-single.md` "Distributed Mode": after `review close`, move the card into `review/` and integrate before `move done`.

**Task Groups**

- A group whose members need no review has one plan. Its orchestrator creates it once every member is in `working/` or `review/` and before any member wraps up. Its `task_ids` and those of its batch name every member that is neither finished nor excluded: Kander refuses to seal a group plan that leaves such a member out, and `add_members` cannot join one to this sealed plan. An unstarted member leaves the group only through `kander coordinator remove-member` after a user decision.
- The batch runs from the group's base to its final delivery commit. After `review close`, continue with the group integration flow in `snippets/orchestrate-integrate.md`; the single-card steps above do not apply.

**Requests**

For that explicit N/A path, replace every `<...>` value below and write the plan to a private absolute path. `base` and `target_commit` are real full SHAs for a Git delivery, including a change to Markdown files only. In a project bound to a repository, a card with no delivery commit (a verification or research card) uses the literal `N/A` for both: it produces no Git delivery and completes from `working/` without publishing one. In such a project, a card whose plan is already a same-SHA no-delivery plan (every batch has the same full SHA as both `base` and `target_commit`, with every role N/A, for example a plan created under earlier rules) also completes from `working/` after its batches close without publishing a delivery or moving into `review/`; new cards still use `N/A` for both. In a project with no registered repository, a card with no delivery commit takes the `HEAD` of the checkout it creates the plan from (the CWD of `review plan`) for both, so base equals target; a non-Git workflow may use `N/A` for both. A no-delivery batch with a SHA target closes while its target is `HEAD` or an ancestor of it, though `HEAD` moved on or the worktree is dirty. A batch with a delivery still closes only at its exact target on a clean worktree. If a batch that never ran has a wrong base or target, correct it with the `retarget_batches` operation of `review extend-plan`; never create a second plan. The `cwd` value must name the same directory as the absolute CWD passed to every evidence command; spellings that differ only as `snippets/review-batches.md` "CWD equivalence" allows (on Windows `C:\...` versus `C:/...`, drive-letter case, a trailing separator) are the same directory.

```json
{
  "schema": 1,
  "sealed": true,
  "plan_id": "<unique-plan-id>",
  "author": "<current-owner>",
  "basis": "no review role applies: <reason and rule basis>",
  "cwd": "<absolute-CWD>",
  "report_language": "<card-LANGUAGE>",
  "task_ids": ["<task-id>"],
  "batches": [{
    "batch_id": "<unique-batch-id>",
    "task_ids": ["<task-id>"],
    "base": "<full-base-SHA-or-N/A>",
    "target_commit": "<full-target-SHA-or-N/A>",
    "requirements": {
      "PMQA": "N/A: <reason and rule basis>",
      "Security": "N/A: <reason and rule basis>"
    }
  }]
}
```

Run `kander review plan <absolute-CWD> <absolute-plan.json>`, then preserve the exact stdout bytes of `kander review aggregate <absolute-CWD> <batch-id>` in a private file. Read `batch.revision` from that JSON and calculate the SHA-256 of the exact file bytes. With `--json` the output is one line, and its `view_hash` field is that digest: use it, and do not hash the line. Use those values in the close request:

```json
{
  "batch_id": "<batch-id>",
  "expected_revision": 1,
  "view_hash": "<SHA-256-of-exact-aggregate-output>",
  "author": "<current-owner>",
  "roles": {},
  "resolved_failures": {},
  "opinions": []
}
```

Run `kander review close <absolute-CWD> <absolute-close-request.json>`. Never guess the revision, reserialize the aggregate before hashing, or treat the N/A closure as a semantic review PASS.
