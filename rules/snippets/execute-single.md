# Claiming and Delivering a Card

`snippets/execute-core.md` holds the execution loop, the completion steps, and the card records. This file holds what only some cards need.

## Claiming, Starting, and Coordination

- Before touching code, obtain the unique entry in `working/`. The two claiming methods are mutually exclusive:

```sh
# Delegate to a new executing agent: start claims and launches atomically
kander start [--agent <configured-agent>] [--launcher <launcher>] <task-id>

# The current agent executes the card itself (explicit request, or intake option 1): claim and record ownership atomically
kander move <task-id> working --owner <agent>
```

- `kander move <task-id> working` applies only when the user asks this session to execute the card (intake option 1, or `EXECUTION_MODE: self` from option 3); option 2 follows `snippets/scheduled-execution.md`. Never `move ... working` before `start` (`start` accepts only `todo`). After a claim failure, re-check the card instead of creating a replacement.
- The temporary task file of `start` contains only the task ID and fixed requirements; the agent command line receives only one instruction to read that file. When `prompt_delivery.mode` is `pane`, that instruction is delivered after TUI readiness instead of argv. First verify configuration per the entry, then read `snippets/execute-core.md`, the card, and project rules. `kander start`, `resume`, and takeover prepare the worktree and task branch and fill in `TASK_BRANCH`. Only a card claimed with `--owner` has none: create them per `KANDER-GIT-RULES.md` "Task Branches" and fill in `TASK_BRANCH` yourself. A stopped non-interactive execution continues with `kander resume` or `kander resume --agent` (`snippets/commands/resume.md`); the launch setting controls automatic dismissal after completion (`snippets/commands/dismiss.md` "Automatic dismissal").

## Distributed Mode

The board lives in `kander server` (`server.url` or default loopback); local-bound projects follow the local path of `KANDER-GIT-RULES.md` "Branches and Worktrees". Standalone delivery by repository binding and review target:

- **Registered repository with delivery commit `C` (`C != base`, including Markdown-only):**
  1. Check integration authorization and gates (`KANDER-GIT-RULES.md` "Commit and Push", plus pause/acceptance/PR rules); if unmet, stay in `working/`, record pending items, and report.
  2. Close and seal the review plan (`kander review finish` / `kander review skip`); never rebase or amend after closing (`snippets/git-sync.md`).
  3. On the credential-holding host with `TASK_BRANCH` set, run `kander deliver <task-id> --decision <reference>` (checks delivery, moves to `review/` publishing `C`, integrates, confirms containment, syncs local target, deletes contained remote task branches on `origin`). Rerun on interruption or when `local_sync.status` is `not-synced` or `steps.cleanup_remote` is `skipped`. On refusal (`via_commit`/PR), follow `snippets/git-integrate.md` and rerun `kander deliver`.
  4. From `review/`, finish (`update`, `residual record`, `move <task-id> done --result completed`, `check`); on failure stay in `review/` and report.
  5. To return `review/` -> `working/` (e.g. after takeover), run `kander move <task-id> working` without `--owner`; claim stays and a sealed plan never reopens.
- **Unregistered repository (`Remote` empty) with delivery commit:** Never move into `review/`; stay in `working/`, integrate per `snippets/git-integrate.md` (named by `kander next`), record delivery evidence in `IMPLEMENTATION`, and finish from `working/` (`update`, `residual record`, `move done`).
- **No delivery commit (`N/A`/`N/A`, or same-SHA all-N/A plan with no published delivery):** Never move into `review/`; finish from `working/`. New no-delivery cards in bound projects use `N/A`/`N/A`; without a published integration receipt, `move done` accepts only these no-delivery forms.

## Dependencies Between Task Cards

Use task IDs of the form `YYYYMMDD-short-slug-task`, unique across the board. Use lowercase ASCII letters and digits with single hyphens between slug components. A missing `PREREQUISITES` line means no dependencies. Follow the format in `snippets/card-content.md` under "Conditional Workflow Fields". Validate all references, reject missing cards, self-dependencies and cycles, and check the combined wait graph with `HANDOFF_TO`.

Before starting, claiming, or implementing a dependent card, verify that each prerequisite is `done/` or `archived/` with `RESULT: completed`, and that the required delivery is contained in the dependent card's current target. A completed card without a delivery satisfies the prerequisite. A `handed_off/`, `cancelled`, or `trashed` card never satisfies a prerequisite on its own; wait for a chain's tail to complete and integrate. Stop on missing evidence, record the blocker and the unblocking condition, and report. A dependency never grants start authority. For the distinct shared checkout sequence, follow `snippets/scheduled-execution.md`. Independent cards and different sequences can run concurrently. Only one executor may write the shared checkout at a time.
