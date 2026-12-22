# Running a Review

Read "Before the First Run" before you run `kander review`; it names the condition for each other section. Read "task context Template" when the review has no card.

## Before the First Run

- Before review, commit all task changes since the review base grouped by concern, keeping the worktree free of uncommitted or untracked files.
- Isolation arguments come only from each reviewer's embedded definition; never replace or loosen them in an invocation. Bypassing Kander to call the reviewer CLI directly is forbidden.
- Take the command line from `kander next`. Read further sections of this file only when their condition holds:
  - A fix round starts: "Incremental Re-Review".
  - More than one role is `required`: "Carrying Conclusions Forward" and `KANDER-REVIEW-RULES.md` "Preconditions and Execution", which gives the order of the roles; with `review_mode` `combined` also "Combined Review".
  - The base, the target, or the task context changes during the review: "Carrying Conclusions Forward".
  - A run fails, is interrupted, or leaves a report that cannot be extracted: "Failed and Unreadable Runs".
  - The reviewer or its backend is unavailable: "When a Reviewer Cannot Run".
  - You compose the command without `kander next`, or review without a card: "Reviews Composed by Hand".

**Review Base**

- The base of a dedicated task branch is the full mainline branch SHA (`KANDER-GIT-RULES.md` "Branches and Worktrees") most recently used to create it from the mainline branch or rebase it onto the mainline branch. Fixes under the same base do not change it.
- The base is frozen once review starts; never chase the mainline branch by rebasing before the loop ends. After a clean integration rebase, the base moves to the new base point; an integration merge commit keeps the reviewed history unchanged. Whether to re-review follows the one-time gate in `snippets/git-integrate.md` "Integration and Cleanup".

**Batch and Evidence**

- A batch is named in the review plan before its first run (at plan creation per `snippets/review-batches.md#plan`, or by `extend-plan` afterwards); `kander review` refuses a batch outside the plan of the card before it creates anything (on refusal or gate diagnostics, read `snippets/review-evidence-gate.md`). The first run supplies `--requirements-file`, an absolute JSON path naming exactly `PMQA` and `Security` with `required` or `N/A: <reason>`, resolved through the precedence and stage rules and identical to the plan entry. Requirements, members, base, task-context bytes, and report language are fixed for the batch. Every later run of the batch passes its frozen `task-context.md`, never the live spec.
- Kander appends one JSON index line per run in `REVIEWS`. Never derive this index from prose, edit the originals, or remove archived evidence.
- Reviewer and main agent use the `OUT_OF_SCOPE` declarations of the task context as the review boundary. Record overstepping findings as unresolved and suggest a follow-up card; scope declarations never suppress finding severity. The one rule that grades by the contract is `snippets/card-content.md` "Adverse Conditions": a stage-one finding whose trigger needs a class that neither the card contract nor a project rules file names is `low`.
- `execution_status=ok`, readable stdout, and a zero exit do not imply semantic PASS; interpret the report through this workflow. Failed or interrupted runs never establish a passing role.

**Review Context**

The review context for roles in each stage is for evidence and navigation; changing the task context is forbidden. Pass it on every round. In the first round it carries the acceptance evidence and the verification records, so that the reviewer checks the commitments against the evidence the author already has. When the command line that `kander next` prints has no review context, add it as the next positional argument after the task context:

```text
Fixes included this round: <fixes for findings accepted in earlier rounds; omit in the first round>
Acceptance evidence: <each acceptance criterion with the test, command, or file that shows it at the delivery commit>
Review focus: <(1)(2)(3) itemized, pointing at where the real risk is this round>
Verification records: <commands run and their results, including items that could not be executed and why>
Known gaps: <what the delivery does not do and where the card records it; omit if none>
Environment gaps: <actual environment problems affecting verification and substitute evidence; omit if none>
```

When other agents did the implementation, say so in the review context and point out the problems already fixed, so the reviewer re-checks similar half-changed states.

## Incremental Re-Review

- Incremental re-review: for the same role under the same base, the second round and later are always incremental, never full. `reviewed-commit` is the commit that role reviewed last round, strictly between base and new HEAD; task-bound invocations derive it from `--previous-run-id` (an explicit value must match), unbound ones supply it positionally. Only `reviewed-commit..commit` is new material: the reviewer verifies item by item that last round's findings are closed and reports only problems introduced, aggravated, or masked by the fix, or breakage of the touched requirements. Unchanged code is accepted; re-auditing it is forbidden.
- On a `PMQA` or historical `QA` incremental review, a prior finding stays open only while its recorded closing check still fails (or, when its report has none, while its recorded trigger still produces the consequence), a location that the prior report listed for the same root cause is not fixed, or the fix special-cases the recorded input or test and leaves the cause in place; it keeps its finding ID and lineage. A new gate finding has one of two bases. First, the fix range introduced, worsened, or concealed a defect that is `blocking` or `high`, or that is `medium` and breaks a commitment or a behavior that held at the previously reviewed commit, in ordinary use or under a named adverse condition; the finding identifies that behavior, the exact change in the fix range, and the consequence at the target. Second, the commitment or behavior that a prior gate finding named still fails with another trigger, in ordinary use or under the condition that the quoted commitment states. Unchanged code supplies context. Every other defect goes in `NON_BLOCKING` as `low` at most. Once prior gate findings are closed and no new gate finding qualifies, the role passes.
- The review context includes every finding from the previous round with the main agent's handling conclusion. Task-bound runs get the original report, the latest disposition of each of its findings, and an index of the role's findings from earlier rounds automatically, with positional review-context as a delimited supplement. When the previous report needed `review interpret`, list the interpreted finding IDs that it does not contain, with their text, in the supplement. Unbound runs get the full context from the caller (fix commit and verification for confirmed items, basis for rejected items, the user's decision on unverifiable stage-one gate findings, and the executing agent's decision and rationale for retained Security risks). The reviewer only checks these facts; the main agent must never omit or rewrite last round's list.
- The first round passes no `reviewed-commit`. A role that PASSed is not re-run (see "Carrying Conclusions Forward"). A base or task context change means a new batch where that role restarts with a full first round. The main agent's verification duty is not reduced by incremental re-review.
- A fix round for a role that already reported on this base is invalid unless it runs in incremental mode. The tool does not refuse another full first round, but closure accepts a successfully executed run outside the selected conclusion chain only as a qualifying parallel duplicate in `superseded_runs` (`snippets/review-batches.md` "close"), and a full re-run after a fix does not qualify as one, so the batch closes only through a user decision that retires one of the two root runs. The only later full first rounds are the retry of a failed run (bound through `resolved_failures`) and the first round of a new batch. When a run starts while another run of the same role in the batch is outside its predecessor chain, `kander review` prints a warning and continues; resolve a parallel duplicate at close as `snippets/review-batches.md` "close" describes.
- A task-bound incremental invocation includes `--previous-run-id`; the predecessor must be fully published for the same batch, base, role, and reviewer. Caller context is a verbatim supplement, never a replacement.
- Keep the batch ID for fixes. To advance its target, pass an absolute `--advance-file` JSON with `previous_target`, `target`, a nonempty `reason`, `deliveries`, and optional `foreign_commits`. `deliveries` maps each task commit in that exact range to the reviewed card's task ID. `foreign_commits` maps every outside commit in the range to a nonempty reason. Every commit in the range must appear in exactly one map; the command verifies range, membership, reasons, and uniqueness before applying a compare-and-swap. Never misrepresent an outside delivery as a task fix. Outstanding executions or incomplete publications settle first, and every assigned finding needs an author disposition first.

## Carrying Conclusions Forward

- All roles of a full review share `CWD`, base, and task context; historical `CSA` and `Hacker` triggered together use the same commit. The task context is the authoritative requirement contract: a string for short tasks, a readable absolute spec path for long tasks (a supervised tail also verifies every stage contract from `review.cards` and publishes `handoff/<HEAD>.json` per `snippets/scheduled-execution.md`). The first run of a batch freezes the task context. Publishing a run appends the review index to the live `spec.md`, so every later run of the same batch, whether another role or an incremental round, passes the absolute path of the frozen snapshot `reviews/<run-id>/task-context.md` from the reviewed card (before publication, `inputs/task-context.md` in the run control directory) instead of the live spec, which retains the original bytes and the batch ID. Put only execution and fix evidence in the supplemental review context. A change to `GOAL`, `USER_DECISIONS`, `EXPECTED_OUTCOME`, `ACCEPTANCE_CRITERIA`, `THREAT_MODEL`, or `OUT_OF_SCOPE` needs a new batch; ticking acceptance criteria per `snippets/execute-core.md` "Card Records" is not a contract change and needs none.
- Under the same base, Security fixes receive only Security incremental re-review; they do not reopen a passed `PMQA` or require a skipped `PMQA` to run. Necessary verification and the mechanical-only exception still apply. If a later, independently required `PMQA` fix substantively changes already-reviewed security code, the enabled security role re-reviews that changed scope. Historical four-role batches likewise do not reopen passed `PM` or `QA` solely because of a security fix; their frozen role requirements and evidence remain unchanged.
- Roles may pass on different commits; within the same base, the final commit must descend from every passing commit.
- Non-integration changes such as switching base, recreating the branch, or a forced rebase during review invalidate all conclusions. The tool cannot drop a batch that a reviewer already ran in (`snippets/review-evidence-gate.md`), so settle open contract and base questions before the first run of a batch. When such a change still arrives, first close the open batch on its current target: the remaining required roles run there, and superseded findings are disposed as `rejected` with the user's quoted decision. A task context change on the same base chain then continues in a new batch of the same, still unsealed plan, starting at the previous closed target and reviewing only the work after it. Report the wasted rounds either way.
- A patch-equal rebase or a merge commit during integration caused by the mainline branch advancing carries conclusions forward per `snippets/git-integrate.md` "One-Time Review Gate"; after such a rebase the pre-rewrite SHA need not remain an ancestor.

## Failed and Unreadable Runs

- A successful run whose readable report has an invalid findings format awaits `review interpret` (`snippets/review-recovery.md` "Interpreting a Readable Report"); never rerun a reviewer merely to repair Markdown.
- Valid structured findings retain automatic extraction. Invalid explicit predecessor relationships still fail validation; interpreter submissions validate those same relationships. Execution failures (including empty output, timeout, process collection, worktree changes, and runtime cleanup), interrupted runs, and historical format failures never become PASS through interpretation. Retry an actual failed run in the same batch with a new run ID: a failed first round retries as a full invocation; a failed incremental round reuses the last valid `--previous-run-id`. Never select failed evidence as predecessor, repeat an already committed advance, or rewrite original failures; bind failed attempts through `resolved_failures`.
- A run whose reviewer process ended before producing a valid report (a signal exit such as 143, a launcher failure, a kill before output) is archived as failed or interrupted. Retry it once immediately in the same batch under the previous bullet, without reporting to the user first. Only when that retry also ends without a report is it a persistent backend failure per "Stage One Backend Failures".
- On POSIX, a run rejected for leftover processes names `reviews/<run_id>/process-evidence.json`; a Windows run has no such file. Read that run's records (process identity, each member's outcome, the cleanup result) to judge the leftover; reviewer prose is never evidence of cleanup. Never rerun the same input to clear the rejection, and retry only after a cause changed. A retry of the same run ID verifies evidence and starts no reviewer.
- Pending reviews allow ordinary updates and moves between working and review. Finish publication before any terminal move. Each publication is atomic. After an interruption, retry the identical invocation with the same run ID. If a finalized run can no longer be published, inspect `review progress`, follow the `review abandon` contract with a user decision reference, and satisfy the role with a new run. For a persistent failure, report it and direct the service operator to `server.log`. An incomplete publication never counts toward batch completion. Use `kander check <task-id>` for diagnosis. Never move a done card back or bypass controlled writes to repair it.

## Combined Review

The configuration's `review_mode.large` and `review_mode.small` are `separate` (the default) or `combined`; view them with `kander config`. Under `combined`, when the batch marks both `PMQA` and `Security` `required`, use `PMQA+Security` for the first round (`snippets/commands/review.md`). Use that scale's `combined_review` Agent, model and effort. When it is configured, differences between the separate role settings do not prevent the combined review. An unset combined group keeps the legacy selection: both separate roles must select the same Agent and the review uses the PMQA model and effort. Card pins and explicit overrides still apply. A Security model or effort pin must agree with the actual invocation after PMQA pins are applied. Run the roles separately when only one applies, when the mode is `separate`, or when the pins prevent combining them.

- The combined review records two ordinary runs, `<run-id>-pmqa` and `<run-id>-security`, in the same batch. Assign, dispose, interpret, aggregate, and close them as two runs; each role keeps its own stage rules, tiers, and conclusion, so `PMQA` must-fix findings and `Security` decisions are handled exactly as in the separate flow.
- It is a first round only. Fix rounds are incremental re-reviews of the role that reported the finding, run on their own with `--previous-run-id <run-id>-pmqa` or `<run-id>-security`.
- A combined report whose role markers are invalid fails both runs; retry with a new run ID, or run the roles separately.
- `review_mode` and `combined_review` are client configuration, never project policy: they control how a first round of two required roles runs.

## Reviews Composed by Hand

Read `snippets/commands/review.md` up to `## Output` first; it holds the forms and arguments.

- Use `kander` on PATH or the absolute path of the selected executable (in PowerShell `& "C:\path\to\kander.exe" review ...`); never assume a copy in `~/.local/bin`.
- Automation launches the selected `kander` executable through a process API argv array, passing `review` and each argument separately. Batch files and Windows PowerShell 5 cannot guarantee lossless argv, so data containing `&|<>^%!`, quotes, or boundary backslashes is never passed through `.cmd` or concatenated shell strings.
- `CWD` is the absolute path of the target worktree; all commit arguments are full SHAs; the base is an ancestor of the commit, `HEAD` equals the commit, and there are no uncommitted or untracked files.
- Only incremental re-reviews use `reviewed-commit`, strictly between base and commit. Task-bound runs derive it from `--previous-run-id` and preserve the prior report and author conclusions automatically; unbound incremental runs require positional reviewed-commit and a nonempty review-context with the complete prior finding list and conclusions.
- For kanban reviews, pass the card with a single `--task <id>` before CWD, together with `--batch-id <id>`. Directory cards in working/review and a common report language are required; legacy file cards are first migrated by offline service maintenance (`kander server maintain --project NAME`).
- Use a distinct `--run-id` per actual reviewer invocation; omit it to get a random ID on stderr and record it. Run and batch IDs are unique across the whole board, not per card, and an ID reused with a different batch or member set is rejected before the reviewer starts. Different roles on one commit share the batch ID with different run IDs; timestamps establish no identity or order. A same-ID retry with identical inputs never launches the reviewer again: it verifies existing evidence and fills missing card publications, and if the original gate process ended before finalization, recovery marks the run interrupted and preserves partial raw output.
- Without task binding, save each role's stdout in a separate report in a private temporary directory outside the target worktree; clean it after the round passes, terminates, or the stage-two decision finishes, explaining first when retaining diagnostics.

## task context Template

A card-bound review passes the card's `spec.md` or its frozen snapshot. Use this template only for a review without a card.

Write `OUT_OF_SCOPE` per `snippets/card-content.md` "Scope Content".

The task context has six fields; keep all of them, write `N/A` when nothing applies, and never fabricate `USER_DECISIONS` or `ACCEPTANCE_CRITERIA`. When using an absolute spec, pass the full contract including any `DISCUSSION`:

```text
GOAL: <what to change and why>
USER_DECISIONS: <directions and trade-offs the user has explicitly decided>
EXPECTED_OUTCOME: <observable, verifiable state after completion>
ACCEPTANCE_CRITERIA: <keep each confirmed verifiable condition item by item>
THREAT_MODEL: <protected assets, trusted principals and realistic attacker capabilities; write N/A for non-security tasks>
OUT_OF_SCOPE: <scope declarations per snippets/card-content.md "Scope Content">
```

## When a Reviewer Cannot Run

**Review Tool Unavailable**

- When the selected reviewer's CLI or the review entry is unavailable on this machine, tell the user "the <reviewer> CLI is not installed on this machine; review cannot be executed" (and that Kander needs reinstalling when the entry itself is missing). Keep the branch and worktree, and give numbered options `1. Retry after installing that CLI`, `2. Restart review with another reviewer`, `3. Skip this review and integrate directly (risk borne by the user; record "not reviewed" in the delivery notes)`, `4. Stop integration`. For a task-bound review, option 3 exists only before the review plan records that batch's role as `required`. After plan creation the requirement is frozen even when no run has started, closure needs a successful run, and the choice is between 1, 2, and 4. For an unbound review, option 3 exists only before its first run.
- Skipping on your own or switching reviewer without the user's explicit designation is forbidden.

**Stage One Backend Failures**

- On a persistent `PMQA` backend failure, never switch reviewer on your own. Keep the branch and worktree, report the failed role, the actual error, and the completed stages, stop integration, and wait for the user to retry, reschedule, or explicitly designate another reviewer. When offering the switch, state its effect per `KANDER-REVIEW-RULES.md` "Reviewer Selection". With no successfully executed run of that role in the batch, only that role is re-run with the new reviewer. After a successful run, the new reviewer's run is a second root run: the batch can still close, but only with the user's decision in `superseded_runs` (`snippets/review-batches.md` "close"), and the findings of the retired run stay binding. Give the user the batch ID, the role, the open finding IDs, and the fix commits awaiting re-review. Switching, waiting for the reviewer, or settling those findings is the user's decision, never inferred or worked around. Only when the user changes the whole reviewer set, the review base, or the task context are all stages voided and restarted from stage one.
- A persistent `Security` backend failure leaves a passed `PMQA` conclusion valid, but it holds the integration: a role named `required` in the batch needs a successful run before the batch can close, and only a closed batch integrates. Record it as "not completed due to backend failure" in the delivery notes and the report, and wait for the user's retry, reschedule, or reviewer switch. Only a role recorded N/A needs no run. On a historical batch with several security roles, the remaining ones still produce their conclusions under the stage two rules.
