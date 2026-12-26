# kander deliver

## Purpose and users

Delivers a standalone card after its review plan is sealed and closed, running the mechanical end-of-card steps in order. Used by the executing agent on the host holding the card's execution credential.

## Syntax

```text
kander deliver <task-id> --decision <reference> [--via-commit <commit>]
```

## Arguments

- `<task-id>`: the standalone card to deliver.
- `--decision <reference>`: required non-blank decision reference passed to the integration record. Must match the local integration operation log if Step 4 is retried before integration finishes.
- `--via-commit <commit>`: optional hand-resolved merge commit (any Git commit ref resolved to a full SHA) used to integrate the closed review target `C` under `containment: via` after a merge conflict.

## Examples

```text
# Deliver a standalone card after closing and sealing its review plan
kander deliver 20261118-example-task --decision "user 2026-11-18: execute the card"

# Deliver a hand-resolved merge commit after a conflict
kander deliver 20261118-example-task --decision "user 2026-11-18: execute the card" --via-commit <merge-commit>
```

## Preconditions

- The card is in `working/` or `review/` (a `done/` card exits 0 with no writes), and this host holds the active execution credential for its current claim generation.
- Bound to a project with a registered repository (origin or local binding) and a reachable service.
- The card's review plan is sealed with every batch closed and has a delivery commit `C` (not a no-delivery plan).
- Integration authorization and any pause, acceptance, or PR gate have already been verified by the agent (`snippets/execute-single.md`).

## Effects

Runs six steps in order, checking each before acting so rerunning after an interruption resumes from the first unfinished step:

1. Resolves the closed review target `C` (the last batch's `target_commit`) and the integration target (`INTEGRATION_TARGET`, else `claim.branch_snapshot`, else `git.branch_mode`).
2. Runs the `kander check delivery` analysis on `C` against its merge-base with the target ref (`origin/<target>` after fetch, or local `<target>` for a local binding). Skipped when Step 3 is already done.
3. Publishes `C` and moves the card to `review/` (`kander move <task-id> review --delivery-commit <C>`). Skipped when already in `review/` with delivery `C` for the current generation.
4. Integrates `C` into `refs/heads/<target>` (`purpose: deliver`, deterministic `operation_id` derived from task ID, generation, and `C`, or `C-<via>` when `--via-commit` is given). With `--via-commit`, `C` stays the delivery commit and the receipt records `containment: via`. Skipped when the server's task integration view already shows completion for the current generation and `C`.
5. Confirms containment of `C` in the target. For an origin project, fast-forwards the local target branch when checked out in a clean worktree (`git merge --ff-only`), fast-forwards the ref with old-value check when unchecked out and an ancestor, creates it from `origin/<target>` if missing, or reports local not synced without stashing or resetting. Local-bound projects confirm containment only.
6. For an origin project and only after Step 5 local sync succeeds: deletes remote `kander-task/<project-id>/<task-id>/*` branches whose tip is contained in `origin/<target>`, and lists and keeps all others. Skipped for local-bound projects or when local is not synced.

All Git commands run in the worktree recorded in the card's execution credential (or the current directory when empty). Never resolves merge conflicts, never stashes or resets local work, and never touches `SUMMARY`, `report.md`, residuals, or `move done`.

## Output

- Text mode prints the commit, target, operation ID, each step's status, delivery check status, integration ID and containment (plus `via_commit` when present), local sync status, deleted and kept remote branches, and the remaining judgmental work (including Step 6 when local is not synced): ticking met acceptance criteria, writing `SUMMARY` or `report.md`, `kander residual record <task-id>`, and `kander move <task-id> done --result completed`. For a card already in `done/`, it prints that the card is complete with no remaining steps and exits 0.
- With `--json`: one JSON object with `task_id`, `already_done` (omitted when false), `commit`, `target`, `target_ref`, `operation_id`, `steps` (`resolve_target`, `check_delivery`, `publish_delivery`, `integrate`, `verify_and_sync`, `cleanup_remote`, each one of `performed`, `already-done`, `not-applicable`, or `skipped`), `delivery_check` (`status`, optional `base_commit`), `integration` (`id`, `containment`, optional `observed_target` and `via_commit`), `local_sync` (`status`: `synced`, `already-synced`, `not-synced`, or `not-applicable`; optional `worktree` and `reason`), `deleted_remote_branches`, `kept_remote_branches` (each `{branch, commit, reason}`), and `remaining`.

Internal shared tails require the trusted shared host. The standalone command cannot publish them. Their integration must contain the cumulative reviewed commit, and cleanup waits for dismissal.

## Rejections

- Card in `backlog/`, `todo/`, `archived/`, or `trash/`, or host without the current generation's execution credential (names the holder host): fails (exit 1) with no writes.
- Missing, blank, or repeated `--decision`, blank or repeated `--via-commit`, or wrong argument count: usage error (exit 2), before sending any request.
- Project without a registered Git repository: fails (exit 1) before any write beyond session binding and points to the Git integration path in `snippets/git-integrate.md` (card stays in `working/`, delivery evidence goes in `IMPLEMENTATION`, completes from `working/`).
- Missing review plan, unclosed batches (points to `kander review finish`), all batches closed but plan unsealed (points to `kander review extend-plan` `seal` in `snippets/review-batches.md`), or no-delivery plan (points to `kander residual record` and `kander move <task-id> done --result completed`): fails (exit 1) with no writes.
- `--decision` differs from the local integration operation log while Step 4 is still incomplete: fails (exit 1) before any write and prints the recorded decision.
- Step 2 returns `review-required` (lists `added_over_limit` and `crossed_limit` candidates; next step: record dispositions per `KANDER-CODE-RULES.md` "Delivery Self-Check", run `kander move <task-id> review --delivery-commit <C>`, then rerun `kander deliver`) or `fail` / error: stops before Step 3 with no writes.
- Invalid `--via-commit` (commit does not exist, does not contain `C`, does not contain `<target>`, or is not pushed to the common remote in an origin project): fails (exit 1) before publishing or claiming the target; target stays unchanged. If `<target>` advanced after the merge commit was created, follows `docs/distributed-integration.md`.
- Step 4 refused for conflict, Git older than 2.38, or missing Git identity: exits non-zero without pushing. Merge `<target>` into the task branch, resolve conflicts, re-verify, push the task branch to `origin` in an origin project, and run `kander deliver <task-id> --decision <reference> --via-commit <merge-commit>`.
- Local-bound target checkout blocked (`integration_target_checkout_blocked`): exits non-zero without stashing, resetting, or discarding changes, and points to `KANDER-GIT-RULES.md` "Local Change Protection".
