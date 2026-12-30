# Executing a Standalone Card

Read this file before the card when you execute a standalone card. For that card, read no other rule file or command contract until "Required Reading", "Triggers", or `kander next` names it. With `KANDER_HANDOFF_STAGE` or `KANDER_HANDOFF_TAIL` set, do all steps of `KANDER-AGENTS.md` and read `snippets/scheduled-execution.md` first; its stage and final-executor instructions override the branch, delivery, and completion steps below.

`file.md#Section` means the section under that heading of a file in the rules root.

## Required Reading

Read the rows marked `both` and the rows of the card's kind: `reviewed` when a role runs a reviewer, otherwise `no review`. Read the rows of one moment in one call. `kander next --read` prints the rows marked `next`; open one yourself only when it printed another section.

| Read | When | Card |
| --- | --- | --- |
| `KANDER-AGENTS.md` | Session start | both |
| `snippets/execute-core.md` | Session start | both |
| `KANDER-CODE-RULES.md` | Before changing code or verifying | both |
| `KANDER-COLLABORATION-RULES.md` | Before you change files, ask the user to choose, or touch credentials | both |
| `KANDER-GIT-RULES.md#Branches and Worktrees` | Before any Git operation | both |
| `KANDER-GIT-RULES.md#Local Change Protection` | Before any Git operation | both |
| `KANDER-GIT-RULES.md#Commit and Push` | Before a commit, push, or integration | both |
| `snippets/git-sync.md` | Around each work item, before review and delivery | both |
| `KANDER-REVIEW-RULES.md#Review Stages` | next: `implement` | both |
| `KANDER-REVIEW-RULES.md#Review Profiles` | A role runs a reviewer | reviewed |
| `snippets/review-run.md#Before the First Run` | next: `review-run` | reviewed |
| `snippets/review-not-applicable.md#Standalone Cards` | No role runs a reviewer | no review |
| `snippets/commands/residual.md#Syntax` | next: `complete` | both |
| `KANDER-REPORTING-RULES.md#Completion Report` | next: `report`, or before a blocked report | both |

## Guided Loop

1. Run `kander config --json --brief` and `kander show <task-id>`, and read the project rules. When `DISCUSSION` links `plan.md`, read it with `kander show --document plan.md <task-id>` before implementing.
2. Run `kander next --read <task-id>`. It prints the phase, the step, the exact command lines, and the rule text for the step.
3. Do the step, then run `kander next <task-id>`. When it prints a phase new to this session, run it again with `--read`. In phase `seal` the step is complete without the section.

- An exact command line that `kander next` prints replaces the contract of that command. When a command refuses, read `## Rejections` of `snippets/commands/<command>.md` before the next attempt.
- Work in the worktree and on the branch that Kander prepared (`TASK_BRANCH`), and confirm the directory against the card. Never create another.
- After the claim, only the executing owner edits or moves the `working/` entry.

## Execution and Completion

- Deliver per the contract, user and project rules, Kander rules, and any user review, PR, or acceptance gate.
- Run long commands (builds, full test suites, `kander review`) in the foreground or a runner-reported background mode (Claude Code: `run_in_background`). Never detach with `&`, `nohup`, `setsid`, `disown`, or `( … ) &`, and never end the turn while a long command runs unless the runner reports completion.
- When a review role runs, create the card's review plan unsealed (`kander review open`, each role `required` or `"N/A: <reason>"`) and seal it only after its last batch closed, when no further commit or contract change is expected (before `review/` in a registered repo, or manual Git integration otherwise); the explicit N/A plan of `snippets/review-not-applicable.md` stays sealed at creation. A sealed plan takes no new batch except one for a card `review progress` lists as `append-cycle-batch` (`seal` omitted or `false`); later commits or frozen-field changes belong to a new card.
- Handle findings with `kander review dispose` and one JSON file per run.
- After delivery, complete the card in this order: tick the met acceptance criteria (leave an unmet one `- [ ]` with the reason in the completion document), write `SUMMARY` or `report.md`, record residuals (`kander residual record <task-id> --file <JSON>` or `--none`), satisfy the review gate (a sealed closed plan or `kander review skip`), run `kander move <task-id> done --result completed` and `kander check <task-id>`, and report from the printed template.
- On failure or pause, keep the actual state and record the blocker and the unblocking condition; write `N/A` for inapplicable steps and never mark unexecuted checks passed.
- Follow the launch instructions for automatic dismissal. Complete the checks and send the report before yielding. If the task file requests a completion signal, append the task ID in parentheses after `done` on the last report line only. Leave dismissal to Kander. When disabled, keep the session open.
- A completed card remains closed. Create a new card for further work.

## Card Records

- Write card documents only with `kander update`. Write `kander show --json <task-id>` to a file, edit a copy of its text in a separate UTF-8 file, and publish that with `kander update <task-id> --document <relative-path> --file <UTF8-input> --expect-revision <revision>`. Take the next revision from the `revision` or `card_revision` that the last write command returned, or from `kander show --brief <task-id>`. After a revision conflict, read the card again and reconcile first. After a lost response, read the card and repeat the command only when its effect is missing.
- A `spec.md` update replaces the whole body. Keep the managed header lines and sections exactly as `kander show` prints them, and keep `TASK_BRANCH` and the implementation and summary records current.
- Once a card enters `todo/`, `GOAL`, `USER_DECISIONS`, `EXPECTED_OUTCOME`, `ACCEPTANCE_CRITERIA`, `OUT_OF_SCOPE`, `SIZE`, `DIFFICULTY`, `RISK`, `SCALE`, `INTEGRATION_TARGET`, and `HANDOFF_TO` are frozen; changing any needs an explicit user decision first. One exception: while the card is in `working/` or `review/`, the executing agent ticks acceptance criteria through ordinary `update`, without a decision file. A tick toggles only the line-start marker of a top-level item between `- [ ] ` and `- [x] `; any other change, including an uppercase `[X]` or an indented item, is a contract change. `THREAT_MODEL` is part of the review task context but not frozen on standalone cards; refine it through ordinary `update` and note the change in `DISCUSSION`.
- Never put tokens, credentials, sensitive service addresses, or personal data that should not stay on this machine in a card.
- The completion document is `SUMMARY` for `SCALE: S` and `report.md` for `M` and `L`; without `SCALE`, `SIZE` `small` and `large` decide the same way. `report.md` is created on completion, never empty, with actual changes, final commits, verification, deviations, unresolved issues, risks, and the acceptance conclusion.
- During implementation, append only key decisions, verification, environment gaps, commits, blockers, and next steps, never the session transcript: at most one dated entry per round, earlier rounds compressed to one summary line each once superseded. Compression keeps the plan details that still apply. Review reports, finding lists, and dispositions are referenced by `reviews/<run_id>/`, never pasted. A card body above roughly 30 KB signals duplicated history. Stable architecture, APIs, and long-term rules still go into repository documentation or project rules.
- The unresolved items list in `SUMMARY` (or `report.md`) holds one line per item. A finding names role, tier, status, and the card-relative path of its disposition record. A role not completed, a missing report section, or a verification gap names the run's sidecar or error log with tier and status `N/A`. With no run (a preflight failure, or a gap outside review) the line names the actual command log or the `IMPLEMENTATION` verification record and says "no run produced", never an invented path.
- `MODELS` is an optional header line for the models and reasoning efforts used to execute the card. `kander new` does not write it: add it after `TASK_BRANCH`. The executing agent records `<agent> <model> <effort>` with its next `update`, using `-` for a value it does not know; never guess a value. When one of the values changes, append ` -> <agent> <model> <effort>` to the same line and keep the earlier entries. A missing, empty, or incomplete line is valid and blocks nothing.

## Output Economy

- Write the output of builds and tests to a file outside the worktree, and show only the failures and the last lines.
- Search first, then read files by line range.
- Never reread a file or a rule whose unchanged text is still in the context.
- Combine independent read-only queries into one call.
- Read the full card only at the first execution and after someone else changed it; otherwise use `kander show --section <NAME> <task-id>` or `--brief`.

After a context compaction, read only this file again, then run `kander next --read <task-id>`. Read another rule again only when its moment or trigger returns.

## Triggers

Read the named text when its condition arrives, before acting; after a missed one, read it and fix non-compliance.

| Condition | Read |
| --- | --- |
| You claim a card yourself, or `TASK_BRANCH` is empty | `snippets/execute-single.md#Claiming, Starting, and Coordination`, `KANDER-GIT-RULES.md` |
| The card has `PREREQUISITES` | `snippets/execute-single.md#Dependencies Between Task Cards` |
| You deliver, integrate, or return a card from `review/` without a printed step | `snippets/execute-single.md#Distributed Mode` |
| `kander deliver` refuses, or a PR or `via_commit` is needed | `snippets/git-integrate.md` |
| The card has a `REQUEST` line | `snippets/request-cards.md` |
| The card names a GitHub issue | `KANDER-ISSUE-RULES.md` |
| The change needs a failure, interruption, concurrency, timing, scale, invalid-state, or version-skew case | `snippets/card-content.md#Adverse Conditions` |
| A frozen field, the scope, or an assessment must change | `snippets/commands/update.md`, `snippets/card-content.md#Contract and Records`, `snippets/card-content.md#Scope Content`, `snippets/card-assessment.md` |
| A user or Leader decision is applied or recorded | `snippets/decisions.md`, `KANDER-KANBAN-RULES.md#Decision Records` |
| You move a card without a printed command, or a board command returns `not_ready` | `KANDER-KANBAN-RULES.md` |
| You need an install path, the location of a setting, or a rule file not named here | `KANDER-LOADING-RULES.md` |
| You write automation that calls `kander`, or a path safety check fails | `KANDER-BASE-RULES.md` |
| A verification starts a Kander server or worker, or runs `kander` against one | `snippets/verify-kander-server.md` |
| You need a command form that neither this file nor `kander next` shows | `snippets/commands/INDEX.md`, then the contract up to `## Output`: `snippets/commands/next.md`, `snippets/commands/show.md`, `snippets/commands/check.md`, … |
| "Review Stages" sets a role to `self` | `snippets/self-review.md` |
| More than one review role runs, or the reviewer is not the configured one | `KANDER-REVIEW-RULES.md` |
| A review report arrives | `KANDER-REVIEW-RULES.md#Conclusions and Failure Handling`, `KANDER-REVIEW-RULES.md#Unresolved Items Summary` |
| You write a review plan by hand (several batches, or `kander review open` refuses) | `snippets/review-batches.md#plan` |
| `kander move <task-id> done` or a review evidence command refuses | `snippets/review-evidence-gate.md`, `snippets/review-recovery.md` |
| The card is terminated, or the executor is lost | `snippets/failure-recovery.md` |
| A new bug or feature request, or other new work outside this card | `KANDER-TASK-INTAKE-RULES.md` |
