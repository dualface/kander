# Executing a Card

## Claiming, Starting, and Coordination

For `KANDER_HANDOFF_STAGE` or `KANDER_HANDOFF_TAIL`, follow `snippets/scheduled-execution.md` first. Its stage and final-executor instructions replace ordinary claim, branch, delivery and completion steps below.

- Before touching code, obtain the unique entry in `working/`. The two claiming methods are mutually exclusive:

```sh
# Delegate to a new executing agent: start claims and launches atomically
kander start [--agent <configured-agent>] [--launcher <launcher>] <task-id>

# The current agent executes the card itself (explicit request, or intake option 1): claim and record ownership atomically
kander move <task-id> working --owner <agent>
```

- `kander move <task-id> working` applies only when the user asks this session to execute the card (intake option 1, or `EXECUTION_MODE: self` from option 3); option 2 follows `snippets/scheduled-execution.md`. Never `move ... working` before `start` (`start` accepts only `todo`). After a claim failure, re-check the card instead of creating a replacement.
- After claiming, only the executing owner edits or moves the `working/` entry.
- The temporary task file of `start` contains only the task ID and fixed requirements; the agent command line receives only one instruction to read that file. When `prompt_delivery.mode` is `pane`, that instruction is delivered after TUI readiness instead of argv. First verify configuration per the entry, then read this snippet, the card, and project rules. `kander start`, `resume`, and takeover prepare the worktree and task branch and fill in `TASK_BRANCH`: work there and never create another. Only a card claimed with `--owner` has none: create them per `KANDER-GIT-RULES.md` "Task Branches" and fill in `TASK_BRANCH` yourself. When `DISCUSSION` links to `plan.md` (`SCALE` `M` or `L`, or a legacy large card), read it with `kander show --document plan.md <task-id>` before implementing. A stopped non-interactive execution continues with `kander resume` or `kander resume --agent` (`snippets/commands/resume.md`); an interactive session stays open until dismissed.

## Execution and Completion

- **Guided standalone loop:** For a standalone card, run `kander next <task-id>` (`snippets/commands/next.md`) at start and after every step, following its `step` and `commands`. Read extra rules or command contracts only when `kander next`'s `read` names them, when a command refuses (read its `## Rejections`), or on a conditional trigger (`PREREQUISITES`, request/issue card, or local server). An exact `kander next` command line for `move`, `residual`, `deliver`, `review`, or `check` replaces pre-reading that contract per `KANDER-AGENTS.md` step 4 until `read` names it or the command refuses.
- Deliver per the contract, user/project rules, Kander rules, and any user review, PR, or acceptance gate.
- Before implementing a standalone card with `PREREQUISITES`, verify each per `snippets/execute-single.md` "Dependencies Between Task Cards" (`done/`, or `archived/` with `RESULT: completed`, contained in this card's resolved integration target; completed no-delivery cards satisfy prerequisites). If any prerequisite is unmet, stop, record the blocker and unblocking condition, and report.
- Run long commands (builds, full test suites, `kander review`) in the foreground or a runner-reported background mode (Claude Code: `run_in_background`). Never detach with `&`, `nohup`, `setsid`, `disown`, or `( … ) &`, and never end the turn while a long command runs unless the runner reports completion.
- Authorizing standalone execution authorizes merge-back to the integration target (`KANDER-GIT-RULES.md` "Branches and Worktrees") and cleanup: once acceptance, verification, and review gates pass, continue automatically through integration, push, local sync, remote task-branch cleanup, and completion unless an explicit pause, acceptance, PR, or branch-retention rule applies.
- Check `KANDER-REVIEW-RULES.md#Review Stages` to decide applicable roles: when none applies, run `kander review skip` (`snippets/review-not-applicable.md#Standalone Cards`); when any role applies, read full `KANDER-REVIEW-RULES.md`, the sections of `snippets/review-run.md` that its first paragraph names for the first run, and `snippets/review-batches.md#plan` (full `snippets/review-batches.md` only when `kander next` names it or when closing/sealing manually). When a review role runs, create the card's review plan unsealed and seal it only after its last batch closed, when no further commit or contract change is expected (before `review/` in a registered repo, or manual Git integration otherwise); the explicit N/A plan of `snippets/review-not-applicable.md` stays sealed at creation. A sealed plan takes no new batch except one for a card `review progress` lists as `append-cycle-batch` (`seal` omitted or `false`); later commits or frozen-field changes belong to a new card (`snippets/review-run.md` "Carrying Conclusions Forward").
- On review findings, `kander next` routes to `snippets/fix-round.md`: dispose every finding and non-blocking item, run `review assign`, required re-reviews or mechanical advances, and close via `kander review finish` (or `kander review close` per `snippets/review-batches.md` on refusal).
- Confirm working directory from card records; record implementation, verification, and unresolved issues. After delivery, tick met acceptance criteria as `- [x]` via `update` (`snippets/card-content.md` "Contract and Records"; leave unmet `- [ ]` with reason in `SUMMARY`/`report.md`), write `SUMMARY` or `report.md`, record residuals (`kander residual record <task-id> --file <JSON>` or `--none`), satisfy the review gate (sealed closed plan or `kander review skip`; on refusal read `snippets/review-evidence-gate.md`), run `kander move <task-id> done --result completed` and `kander check`, and report from the printed template (`KANDER-REPORTING-RULES.md` "Completion Report").
- On failure or pause, keep actual state and record blocker and unblocking condition; write `N/A` for inapplicable steps and never mark unexecuted checks passed.
- A completed card remains closed. Create a new card for further work.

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

Before starting or claiming a dependent card, verify that each prerequisite is `done/` or `archived/` with `RESULT: completed`, and that the required delivery is contained in the dependent card's current target. A `handed_off/`, `cancelled`, or `trashed` card never satisfies a prerequisite on its own; wait for a chain's tail to complete and integrate. Stop on missing evidence and record the blocker. A dependency never grants start authority. For the distinct shared checkout sequence, follow `snippets/scheduled-execution.md`. Independent cards and different sequences can run concurrently. Only one executor may write the shared checkout at a time.
