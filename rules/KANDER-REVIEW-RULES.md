# Review Rules

These rules decide when a review is triggered and how it runs. Arguments and the read-only gate for a single `kander review` are in `KANDER-BASE-RULES.md`. The Git mechanisms for rebase, merge-back, and cleanup mentioned here are in `KANDER-GIT-RULES.md`.

## Reviewer Selection

- Reviewers are the built-in agents plus any configured agent that declares a review template (`args.review` together with `review.*`). The public review entry on all platforms is `kander review` of the global `kander` (per `KANDER-LOADING-RULES.md` "Scope").
- Built-in isolation arguments live on each agent's definition. A custom reviewer's read-only posture is the definition author's responsibility; Kander still validates the result and isolates review-private directories. Apart from CLI and isolation arguments, every rule here is identical for all reviewers.

| reviewer | argument | CLI | isolation |
| -------- | -------- | --- | --------- |
| Codex | `codex` | `codex` | from the embedded definition |
| Claude | `claude` | `claude` | from the embedded definition |
| Grok | `grok` | `grok` | from the embedded definition |
| Cursor | `cursor` | `cursor-agent` | from the embedded definition |
| Pi | `pi` | `pi` | from the embedded definition |
| Devin | `devin` | `devin` | from the embedded definition |
| OpenCode | `opencode` | `opencode` | from the embedded definition |
| Kimi | `kimi` | `kimi` | from the embedded definition |
| Droid | `droid` | `droid` | from the embedded definition |
| Antigravity CLI | `agy` | `agy` | from the embedded definition |
| custom | the agent name | `review.path` or `path` | author's responsibility |

**Reviewer Isolation**

- Codex runs a sandbox-enforced read-only shell inside the target worktree. Grok adds its shell tool to its read and search tools, auto-approves them, keeps its edit and write deny rules, and relies on the prompt and post-run verification. Claude runs with its full toolset minus `Edit` and `Write`. Pi uses its default tools and resource loading and relies on the prompt and post-run verification. Cursor approves tool calls without an interactive prompt and relies on the prompt and post-run verification. Devin auto-approves every tool under `--permission-mode dangerous` and has no enforced read-only sandbox, so read-only relies on the prompt and post-run verification. OpenCode runs under an `OPENCODE_PERMISSION` policy that denies every action except `bash`/`read`/`glob`/`grep`/`list`/`external_directory`, plus the prompt and post-run verification. Kimi runs under a `--agent-file` profile that allowlists `Read`/`Grep`/`Glob`/`Bash` and denies write, subagent, and interaction tools, plus the prompt and post-run verification. Droid runs `droid exec` at its default read-only autonomy, which ends the run on any write, plus the prompt and post-run verification. Antigravity CLI runs under a `--settings` policy that allows shell commands and denies writes, MCP, and network tools, plus the prompt and post-run verification; it can read the installed rules directory. Kander validates every reviewer's output and afterwards checks the Git-visible state of the target worktree, which does not detect writes outside it or to ignored paths inside it. Leftover processes and runtime cleanup failures reject the result. On POSIX, a leader that exits with 0 gets a short bounded recheck first. Kander records a member as exited when a completed observation confirms its exit.
- A UTF-8 bootstrap task file in the protected review runtime names a separate `review-contract.md`; the reviewer reads both completely and does not modify either file. The reviewer receives only a short instruction naming the bootstrap file (on stdin by default, or through `{instruction}` in argv when the definition says `review.stdin: none`). Isolation arguments come only from each reviewer's embedded definition; never replace or loosen them in an invocation to unify implementations or accommodate Windows.
- `PMQA` and `Security` each select a reviewer from the first explicit source by precedence. The sources, highest first, are: the current user instruction; the nearest project `AGENTS.md` or `CLAUDE.md`; the user's global rules; the role configuration of the current scope (read by `kander review`; Codex when no configuration exists). Read rule files required for this judgment if not yet loaded; an unreadable one counts as unspecified.
- A bound card's `REVIEW_<ROLE>_AGENT`/`_MODEL`/`_EFFORT` pins (`snippets/commands/start.md` "Card Pins") are the user's recorded choice for that card. Task-bound `kander review` applies them over the configuration. Every card of one run must pin the role identically (pinned on one and unset on another is a conflict), and a different explicit reviewer fails. To use another reviewer, change the pin through a contract decision first.
- Different roles may use different reviewers. Fix re-runs and conclusion confirmation for one role keep the reviewer selected for that role in the current batch: the incremental chain requires the same reviewer, and closure accepts a successfully executed run outside the selected conclusion chain as a qualifying parallel duplicate in `superseded_runs`, or as a root run the user retired with a decision reference in that same map (`snippets/orchestrate-review.md` "close"). A user-designated switch inside a batch needs no such record while that role has no successfully executed run there (failed runs are bound through `resolved_failures`); after a successful run, the new reviewer's run is a second root run, and the batch closes only with that decision.
- Below, "reviewer" means the one selected for the current role and "review entry" means `kander review` of the global `kander`. "Main agent" is the agent that verifies findings and talks to the user. For a single card, it is the executing agent. For a task group, it is the orchestrator for batch scheduling, aggregation, and user decisions, and each executing agent for its own assigned findings (see `snippets/orchestrate-review.md` "Verification Split Between Orchestrator and Executing Agent"). "Delivery notes" means the card's `SUMMARY` (or `report.md` when the card's documents use it, `snippets/card-assessment.md`) and, for a non-kanban task, the final delivery message.

## Review Roles

The only runnable roles are `PMQA` (stage one) and `Security` (stage two), both defaulting to `auto`. `skip` means N/A unless a higher-precedence source requires the role; `required` means the role runs once review is triggered unless a higher-precedence source skips it. New invocations and two-key batches accept only these two names and their case aliases; the command role `PMQA+Security` of a combined review is not a batch role and records one run of each (see "Combined Review").

- `PMQA` first checks whether the delivery meets the confirmed commitments in the task context, including explicit performance targets and required implementation constraints. Each PM finding cites the commitment and the observable shortfall. An alternative implementation that satisfies the commitments passes PM acceptance. QA then checks architecture, correctness, regressions, testing, and code quality under "Goals and Boundaries". Finding IDs use the `PMQA-` prefix.
- `Security` first traces untrusted inputs across trust boundaries, then verifies realistic end-to-end exploit chains, reporting each root cause once and stating explicitly when no qualifying vulnerability was found. Finding IDs use the `Security-` prefix.
- Reviewer selection, models, large/small policies, incremental chains, verification, and failure handling apply equally to both roles. Never switch an existing run chain into a different role.
- New plans and batches use exactly the two keys `PMQA` and `Security`, each `required` or `N/A: <reason>`; a later batch appended to a historical four-role plan also uses the two-key form, and each batch freezes its own role set.

### Historical four-role evidence

`schema_version` stays 1 and existing plan, batch, run, index, manifest, closure, disposition, waiver, and recovery artifacts are never rewritten. Reading, same-ID retries, and close accept exact 2-key, 4-key (`PM`, `QA`, `CSA`, `Hacker`) and 6-key (those plus `PMQA` and `Security`) requirement objects. A run is admitted only when that batch's own requirements mark the role `required`, so an open four-key batch with `PM: required` may still complete a PM run and close. Waived stays valid for historical `CSA`/`Hacker` records and for `Security`, refused for `PMQA` and historical `PM`/`QA`.

## Goals and Boundaries

- Review goal: the plan or user goal is fully and correctly implemented, the flow is closed, and there are no directly related logic holes or regressions. Expanding the task scope is forbidden.
- `PMQA`'s quality portion first checks project architecture, module responsibilities, dependency direction, public boundaries, and integration patterns, then directly related correctness, regressions, testability, and code quality (single responsibility, readability, change locality, coupling and duplication, error and resource handling). For duplicate implementations or bypassed layers, a gate finding cites the explicit architectural boundary violated by the change or demonstrates a concrete defect on a reachable path. QA performs no general performance review; explicit performance acceptance is checked by the contract portion, and an obvious complexity regression introduced by the range with a citable realistic trigger goes to NON-BLOCKING only.
- `PMQA` findings are limited to realistically reachable problems within the task context, existing contracts, or the code and module boundaries touched this round. Exhaustively stacked conditions, extreme edge cases, fabricated failures, or low-realism problems are forbidden; stop once task-related realistic risks are covered.
- Only handle problems introduced, aggravated, or masked by this task. Existing problems that are neither do not require fixes, do not block review or integration, and are not sent to the user, unless the user explicitly includes them.
- If a review result requires changing business logic, user flow, or external contracts beyond the user's explicit goal, explain the impact and let the user decide; implementing that change on a review conclusion alone is forbidden.
- For any issue needing the user's decision, the main agent explains each item in detail (problem, trigger condition, actual impact, suggested handling, the role that raised it) and gives numbered options. Abstract options are forbidden. Never lose source attribution when aggregating.
- Runtime environment problems that affect verification credibility, delivery usability, or user data safety are reported explicitly. Unless the change directly introduces, aggravates, or masks them, or the user asks, record them only as a verification fact; judging them alone as blocking, high, or medium is forbidden.

## Preconditions and Execution

- Review triggering uses a whitelist: a task enters review only when it hits an entry below; no hit means no automatic review. An explicit user request enters unconditionally.
  1. An explicit feature development or bug fix task.
  2. Code changes beyond the small-change threshold: more than 1 code file changed relative to the review base, or added plus deleted lines exceeding 10. `git diff --numstat <base>..<commit>` is the source of truth; count only code files, excluding `*.md` and `*.markdown`; binary files are exempt.
  3. Security-sensitive changes, regardless of size: authentication and authorization, credentials, cryptography, permission checks, sandbox and isolation arguments, or other logic on a security boundary.
  4. External contract changes: adding, modifying, or removing CLI arguments, configuration schema, persisted data formats, network or plugin APIs.
  5. Irreversible or cross-data operations: data migration scripts, bulk rewriting or deleting of user data, anything a simple rollback cannot recover.
  6. Changes to build, install, release, CI, or the review gate flow itself.
  7. Dependency changes: adding, upgrading, or removing external dependencies.
  8. Test removal or loosening: deleting or skipping tests, relaxing assertions, reducing coverage.
  9. Deleting or renaming public modules, or cross-module refactoring.
- The whitelist is judged by the task's actual changes and the user's wording, not by title or labels; rephrasing a task to bypass review is forbidden.
- When review is skipped because nothing hit, tell the user before integration "this task did not trigger the review whitelist and did not go through the review loop" and state the change scope (files changed, lines added and deleted). Silent skipping is forbidden. This is a notice, not a question: send it and continue into integration without waiting for a reply. If the user requests a review before the card completes, run the full flow; a later request is new work.

**Review Tool Unavailable**

- When the selected reviewer's CLI or the review entry is unavailable on this machine, tell the user "the <reviewer> CLI is not installed on this machine; review cannot be executed" (and that Kander needs reinstalling when the entry itself is missing). Keep the branch and worktree, and give numbered options `1. Retry after installing that CLI`, `2. Restart review with another reviewer`, `3. Skip this review and integrate directly (risk borne by the user; record "not reviewed" in the delivery notes)`, `4. Stop integration`. For a task-bound review, option 3 exists only before the review plan records that batch's role as `required`. After plan creation the requirement is frozen even when no run has started, closure needs a successful run, and the choice is between 1, 2, and 4. For an unbound review, option 3 exists only before its first run.
- Skipping on your own or switching reviewer without the user's explicit designation is forbidden.
- Before review, commit all task changes since the review base grouped by concern, keeping the worktree free of uncommitted or untracked files.
- Before review, the author completes `KANDER-CODE-RULES.md` "Delivery Self-Check" and records it. Apply the usual severity tiers to findings the self-check should have caught. Close qualifying mechanical gate findings per "Fixed archiving". Record the missed check on the card. Its tier and disposition determine the repair obligation. A non-blocking item may be deferred with a basis and cannot by itself require another fix round.

**Review Base**

- The base of a dedicated task branch is the full mainline branch SHA (`KANDER-GIT-RULES.md` "Branches and Worktrees") most recently used to create it from the mainline branch or rebase it onto the mainline branch. Fixes under the same base do not change it.
- The base is frozen once review starts; never chase the mainline branch by rebasing before the loop ends. After a clean integration rebase, the base moves to the new base point; an integration merge commit keeps the reviewed history unchanged. Whether to re-review follows the one-time gate in `snippets/git-integrate.md` "Integration and Cleanup".

A standard review has two stages. Whether each role runs is resolved per "Review Stages" and its focus per "Review Profiles"; skipped roles are marked N/A. Stage one is `PMQA`; stage two is `Security` after stage one passes, except that a combined first round runs both at once (see "Combined Review"). Non-mechanical fixes receive incremental re-review by the role that reported them. Security fixes do not reopen PMQA:

```text
[1] PMQA   First round. Contract portion: whether the implementation fully meets the task context;
                quality portion: functional correctness, regressions, tests and code quality; a skipped role is marked N/A and passes directly
     |  Must-fix findings --> fix and commit (same base, new HEAD)
     |                          --> incremental re-review --> back to [1] until PMQA passes
     |  Only mechanical must-fix items left --> fix and commit, main agent verifies mechanically --> PMQA passes on the new HEAD without re-running
     v  Enabled stage-one role passes
[2] Security  Decided by stage policy and trigger conditions; required overrides trigger conditions; when it does not run, mark N/A and pass directly
     |  Finding --> executing agent verifies and decides
     |          --> fix and verify --> applicable Security incremental re-review [2]
     |          --> retain risk or reject with evidence --> record basis and report unresolved item
     v  Stage ends
   Review complete --> show all unresolved items to the user --> enter the integration flow
```

- Incremental re-review: for the same role under the same base, the second round and later are always incremental, never full. `reviewed-commit` is the commit that role reviewed last round, strictly between base and new HEAD; task-bound invocations derive it from `--previous-run-id` (an explicit value must match), unbound ones supply it positionally. Only `reviewed-commit..commit` is new material: the reviewer verifies item by item that last round's findings are closed and reports only problems introduced, aggravated, or masked by the fix, or breakage of the touched requirements. Unchanged code is accepted; re-auditing it is forbidden.
- On a `PMQA` or historical `QA` incremental review, retain the finding ID and lineage for an unresolved root cause. Each new `blocking`, `high`, or `medium` finding identifies the behavior at the previously reviewed commit, the exact change in the fix range, and the newly introduced, worsened, or concealed consequence at the target. Unchanged code supplies context. Non-blocking items in the fix range go in `NON_BLOCKING`. Once prior gate findings are resolved and no new gate finding qualifies, the role passes.
- The review context includes every finding from the previous round with the main agent's handling conclusion. Task-bound runs get the original report, author records, and batch view automatically, with positional review-context as a delimited supplement. Unbound runs get the full context from the caller (fix commit and verification for confirmed items, basis for rejected items, the user's decision on unverifiable stage-one gate findings, and the executing agent's decision and rationale for retained Security risks). The reviewer only checks these facts; the main agent must never omit or rewrite last round's list.
- The first round passes no `reviewed-commit`. A role that PASSed is not re-run (see "Carrying Conclusions Forward"). A base or task context change means a new batch where that role restarts with a full first round. The main agent's verification duty is not reduced by incremental re-review.
- A fix round for a role that already reported on this base is invalid unless it runs in incremental mode. The tool does not refuse another full first round, but closure accepts a successfully executed run outside the selected conclusion chain only as a qualifying parallel duplicate in `superseded_runs` (`snippets/orchestrate-review.md` "close"), and a full re-run after a fix does not qualify as one, so the batch closes only through a user decision that retires one of the two root runs. The only later full first rounds are the retry of a failed run (bound through `resolved_failures`) and the first round of a new batch. When a run starts while another run of the same role in the batch is outside its predecessor chain, `kander review` prints a warning and continues; resolve a parallel duplicate at close as `snippets/orchestrate-review.md` "close" describes.
- Severity tiers: every role labels its output with the six tiers below. Structured findings require a tier. For a readable report awaiting interpretation, the receiving main agent records the supported tier and its basis through `review interpret`; legacy reports retain `map-legacy`. Never infer no findings from a missing tier or malformed format.

| Tier        | Meaning                                                                                                        | Must fix |
| ----------- | -------------------------------------------------------------------------------------------------------------- | -------- |
| `blocking`  | Goal not met, or data corruption, security failure, main flow unusable                                         | Yes      |
| `high`      | Certain failure or regression on a common path, clear trigger                                                  | Yes      |
| `medium`    | Real defect with concrete impact on a path realistic use reaches                                               | Yes      |
| `low`       | Real defect needing stacked conditions, abnormal timing, or corrupted state; or minor, recoverable consequence | No       |
| `recommend` | Not a defect, but should change per project rules or conventions                                               | No       |
| `suggest`   | Optional improvement; the trade-off is up to the owner                                                         | No       |

- For `PMQA` and historical `QA`, grade inaccurate documentation or comments, dead code, and redundant tests by their demonstrated impact. Gate a finding only for a material consequence. Record minor discrepancies and harmless cleanup as non-blocking when worth reporting. For the other roles these three categories still have a minimum tier of `medium`. False coverage of a required behavior is a logic defect and needs a test that exercises it.
- Fixed archiving applies to gate findings in those three categories. In the structured item, the reviewer sets `mechanical` to exactly `documentation`, `dead-code`, or `redundant-test`; `[mechanical]` in human-readable prose is only a display tag and is not the machine binding. They are dispatched with the gate findings, fixed and committed, and closed by the main agent's mechanical evidence. For `documentation`, retain the sentence-by-sentence comment comparison. For `dead-code`, retain the reference search output; when the fix also deletes tests, list the existing retained locations of every coverage requirement the reviewer asked to preserve, with file and test names. If preserving that coverage requires adding or moving test code, the item cannot close on mechanical evidence alone and needs incremental re-review. For `redundant-test`, provide an assertion correspondence table: map every input, assertion, and error branch of each deleted test to its existing retained coverage, with file and test names. If any entry has no retained coverage, the item cannot close on mechanical evidence alone; preserve or move the unmatched assertions and include that repair in incremental re-review. A mechanical-only round is one whose confirmed must-fix items are all mechanical. Its repair range runs from that role's last reviewed commit to the commit on which the role passes (`passed_at` in the closure request). The round skips a reviewer re-run only when this range contains no changes other than mechanical fixes that qualify for closure on this evidence; the role passes at `passed_at` after mechanical verification. If the range contains any other changes, that role incrementally re-reviews the repair range. When mixed with non-mechanical items, incremental re-review covers the non-mechanical fixes and any other changes that do not qualify for mechanical closure, and states which mechanical items the caller closed. Follow `snippets/orchestrate-review.md` "close" for the closure evidence and Git checks. When the reviewer omits the field, the main agent may independently classify the item per the definition and records the absent reviewer label; classifying non-mechanical defects as mechanical to skip re-review is forbidden.
- Tiers use the English identifiers above. `blocking`, `high`, `medium` go in the report's `FINDINGS` array; the rest in `NON_BLOCKING`. Both arrays are required for automatic extraction and for a submitted interpretation. A readable report missing the machine format awaits `review interpret` instead of a reviewer rerun. Read the entire report; never treat a missing section as an explicit zero-finding conclusion. Record any missing non-blocking section on the unresolved list.
- Must-fix threshold: in stage one, verified and accepted `blocking`, `high`, and `medium` findings must be fixed. In stage two the executing agent decides as described below. `low`, `recommend`, and `suggest` never block review or integration and never open a fix round, but closure still requires the assigned author's disposition (`fixed`, `deferred`, or `rejected`, each with a basis) for every one of them. They therefore travel to the author in a bound `--kind fix` dispatch whose evidence references every assigned `FINDINGS` and `NON_BLOCKING` item for that card (either set alone, or both). The dispatch message lists each item with role and tier, marking non-blocking ones "disposition only"; existing author originals on the lineage are included. A disposition-only round that changes no code does not re-run the reviewer: the author completes it with `move review` on the unchanged delivery SHA. If a non-blocking item is fixed by changing production logic, the role that reported it incrementally re-reviews the repair range. To avoid that re-review, defer the item to a follow-up card. In a mechanical-only round, defer non-blocking items or treat the round as requiring incremental re-review; never include their fixes in a range intended for closure on mechanical evidence alone. Non-blocking items stay on the card's unresolved list with the author's disposition for the next delivery or a follow-up card. A dispatch that asks the author to "triage" without listing items with role and tier is forbidden.
- In stage two, the executing agent verifies every assigned Security finding (including historical CSA/Hacker findings) and decides whether to address it within the task contract. For a gate finding, fix and verify it, reject it on documented factual or scope grounds, or record the residual risk as `waived` with policy `accepted-risk`. Give the evidence, impact, and reason for leaving a risk unresolved. If verification is incomplete, identify the missing evidence and account for the uncertainty in the decision. Report retained risks in the delivery notes. The decision requires no user reply. Apply the ordinary non-blocking dispositions to the other tiers.

**Invocation Arguments**

- With no reviewer specified: `kander review <CWD> <base-commit> <commit> <role> <task-goal|absolute-spec-path> [review-context] [reviewed-commit]`, dispatched by configuration; with one: `kander review <reviewer> <CWD> ...`. Use `kander` on PATH or the absolute path of the selected executable (in PowerShell `& "C:\path\to\kander.exe" review ...`); never assume a copy in `~/.local/bin`.
- Automation launches the selected `kander` executable through a process API argv array, passing `review` and each argument separately. Batch files and Windows PowerShell 5 cannot guarantee lossless argv, so data containing `&|<>^%!`, quotes, or boundary backslashes is never passed through `.cmd` or concatenated shell strings. Bypassing Kander to call the reviewer CLI directly is forbidden.
- `CWD` is the absolute path of the target worktree; all commit arguments are full SHAs; the base is an ancestor of the commit, `HEAD` equals the commit, and there are no uncommitted or untracked files.
- Only incremental re-reviews use `reviewed-commit`, strictly between base and commit. Task-bound runs derive it from `--previous-run-id` and preserve the prior report and author conclusions automatically; unbound incremental runs require positional reviewed-commit and a nonempty review-context with the complete prior finding list and conclusions.

**Carrying Conclusions Forward**

- All roles of a full review share `CWD`, base, and task context; historical `CSA` and `Hacker` triggered together use the same commit. The task context is the authoritative requirement contract: a string for short tasks, a readable absolute spec path for long tasks. The first run of a batch freezes the task context. Publishing a run appends the review index to the live `spec.md`, so every later run of the same batch, whether another role or an incremental round, passes the frozen snapshot `reviews/<run-id>/task-context.md` from a member card instead of the live spec. Put only execution and fix evidence in the supplemental review context. A change to `GOAL`, `USER_DECISIONS`, `EXPECTED_OUTCOME`, `ACCEPTANCE_CRITERIA`, `THREAT_MODEL`, or `OUT_OF_SCOPE` needs a new batch; ticking acceptance criteria per `snippets/card-content.md` "Contract and Records" is not a contract change and needs none.
- Under the same base, Security fixes receive only Security incremental re-review; they do not reopen a passed `PMQA` or require a skipped `PMQA` to run. Necessary verification and the mechanical-only exception still apply. If a later, independently required `PMQA` fix substantively changes already-reviewed security code, the enabled security role re-reviews that changed scope. Historical four-role batches likewise do not reopen passed `PM` or `QA` solely because of a security fix; their frozen role requirements and evidence remain unchanged.
- Roles may pass on different commits; within the same base, the final commit must descend from every passing commit.
- Non-integration changes such as switching base, recreating the branch, or a forced rebase during review invalidate all conclusions. Because every batch with reviewer runs must still close, first close the open batch on its current target: the remaining required roles run there, and superseded findings are disposed as `rejected` with the user's quoted decision. A task context change on the same base chain then continues in a new batch of the same, still unsealed plan, starting at the previous closed target and reviewing only the work after it. When the user wants the closed range re-reviewed under the new contract, or when the base or the history changed, continue as new work under new cards and a new plan per `snippets/orchestrate-review.md` "Group-Level Review for Task Groups". Report the wasted rounds either way.
- A patch-equal rebase or a merge commit during integration caused by the mainline branch advancing carries conclusions forward per `snippets/git-integrate.md` "One-Time Review Gate"; after such a rebase the pre-rewrite SHA need not remain an ancestor.

**Report Files and Stable Identity**

- Without task binding, save each role's stdout in a separate report in a private temporary directory outside the target worktree; clean it after the round passes, terminates, or the stage-two decision finishes, explaining first when retaining diagnostics.
- For kanban reviews, pass every reviewed card with repeated `--task <id>` before CWD, together with `--batch-id <id>`. Directory cards in working/review and a common report language are required; legacy file cards are first migrated by offline service maintenance (`kander server maintain --project NAME`).
- A batch is named in the review plan before its first run (at plan creation, or by `extend-plan` afterwards) per `snippets/review-evidence-gate.md` "Review Evidence Completion Gate"; `kander review` refuses a batch outside the plan of any of its members before it creates anything. The first run supplies `--requirements-file`, an absolute JSON path naming exactly `PMQA` and `Security` with `required` or `N/A: <reason>`, resolved through the precedence and stage rules and identical to the plan entry. Requirements, members, base, task-context bytes, and report language are fixed for the batch. If the live spec changes or moves, later roles, fix rounds, and retries pass the absolute path to the archived `task-context.md` (available under `inputs/task-context.md` in the run control directory before publication) to retain the original bytes and batch ID.
- Use a distinct `--run-id` per actual reviewer invocation; omit it to get a random ID on stderr and record it. Run and batch IDs are unique across the whole board, not per card, and an ID reused with a different batch or member set is rejected before the reviewer starts. Prefer the generated run ID; when you must choose an ID yourself, prefix it with the task ID (or the task-group ID for a batch), for example `<task-id>-pmqa-1`, and never use short generic names such as `pmqa-1` or `s2-pmqa-1`. Different roles on one commit share the batch ID with different run IDs; timestamps establish no identity or order. A same-ID retry with identical inputs never launches the reviewer again: it verifies existing evidence and fills missing card publications, and if the original gate process ended before finalization, recovery marks the run interrupted and preserves partial raw output.
- A task-bound incremental invocation includes `--previous-run-id`; the predecessor must be fully published for the same batch, base, role, and reviewer. Caller context is a verbatim supplement, never a replacement.
- Keep the batch ID for fixes. To advance its target, pass an absolute `--advance-file` JSON with `previous_target`, `target`, a nonempty `reason`, `deliveries`, and optional `foreign_commits`. `deliveries` maps each batch-member commit in that exact range to its task ID. `foreign_commits` maps every outside commit in the range to a nonempty reason. Every commit in the range must appear in exactly one map; the command verifies range, membership, reasons, and uniqueness before applying a compare-and-swap. Never misrepresent an outside delivery as a batch task fix. Outstanding executions or incomplete publications settle first, and every assigned finding needs an author disposition first.
- Each card retains complete immutable originals under `reviews/<run_id>/` (input context, raw output, logs, any valid report, `process-evidence.json` when a reviewer process group member was observed on POSIX, sidecar, manifest), also for failed launches after intent creation, timeouts, invalid output, leftover processes, and cleanup failures; preflight failures invent no run. The report language freezes from card LANGUAGE, falling back to configuration only when absent. The tool appends one JSON index line per run in REVIEWS. Never derive this index from prose, paste reports into the body, edit originals through update, or remove archived evidence. Only Kander's own cleanup after a move into `archived/` removes it (`KANDER-KANBAN-RULES.md` "Archived Review Evidence").
- A new, successfully executed review with nonempty readable text but an invalid findings format remains execution-successful and awaits interpretation. The receiver reads the complete original and submits `review interpret` with the run ID, exact report hash, author, basis, completeness attestation, structured findings, and exact original line ranges/quotes. Keep the original report and execution facts unchanged; never rerun a reviewer merely to repair Markdown. `aggregate` shows `findings_status: pending`, `progress` lists `interpretation:<run-id>`, and assignment, incremental consumption, close, and done remain blocked until the interpretation is valid.
- Valid structured findings retain automatic extraction. Invalid explicit predecessor relationships still fail validation; interpreter submissions validate those same relationships. Execution failures (including empty output, timeout, process collection, worktree changes, and runtime cleanup), interrupted runs, and historical format failures never become PASS through interpretation. Retry an actual failed run in the same batch with a new run ID: a failed first round retries as a full invocation; a failed incremental round reuses the last valid `--previous-run-id`. Never select failed evidence as predecessor, repeat an already committed advance, or rewrite original failures; bind failed attempts through `resolved_failures`.
- A run whose reviewer process ended before producing a valid report (a signal exit such as 143, a launcher failure, a kill before output) is archived as failed or interrupted. Retry it once immediately in the same batch under the previous bullet, without reporting to the user first. Only when that retry also ends without a report is it a persistent backend failure per "Stage One Backend Failures".
- On POSIX, a run rejected for leftover processes names `reviews/<run_id>/process-evidence.json`; a Windows run has no such file. Read that run's records (process identity, each member's outcome, the cleanup result) to judge the leftover; reviewer prose is never evidence of cleanup. Never rerun the same input to clear the rejection, and retry only after a cause changed. A retry of the same run ID verifies evidence and starts no reviewer.
- `execution_status=ok`, readable stdout, and a zero exit do not imply semantic PASS; interpret the report through this workflow. Failed or interrupted runs never establish a passing role.
- Pending reviews allow ordinary updates and moves between working and review; finish publication before any terminal move. A member that leaves anyway takes no copy, and the run settles for the members that remain. A finalized run that can never be published (the writer secret is lost, the client differs, or a member's claim was taken over) is retired with `review abandon` and a user decision reference, and a new run satisfies the role; a run with no member in working or review needs one member moved back to working first, then the abandon. Each card publication is atomic, and a cross-card failure preserves successful publications, reports each failed card, and exits nonzero. After an interrupted board transaction, wait for the server to complete it. The running server replays it once the cause of the write failure is fixed. The server also replays unfinished transactions at startup. Retry the identical invocation with the same run ID after recovery. If the failure persists, report it and direct the service operator to `server.log`. If the log reports a replay conflict, the service operator inspects the preserved evidence. An incomplete publication never counts toward batch completion, and `kander check <task-id>` still diagnoses it; never move a done card back or bypass controlled writes to repair it.
- `kander check` validates intents, manifests, indexes, original hashes, language, membership, and predecessor relations; it infers no semantic PASS and closes no batch. Reviewer isolation and end-of-run worktree verification always apply.

## Review Stages

Beyond "Review Profiles" and the whitelist, whether each role runs is constrained by the stage policy. The configuration's `review_stages` specifies `auto`, `skip`, or `required` for `PMQA` and `Security`, per task scale as `review_stages.large` and `review_stages.small` (a legacy flat `{role: mode}` object applies to both scales); missing roles default to `auto`. View it with `kander config`.

Resolve each role from the first explicitly specified source by precedence:

1. The user instruction for the current task.
2. The project-level `AGENTS.md` or `CLAUDE.md` nearest to the target file; when unspecified, the user's own global rules.
3. The `review_stages` value for this card's `SIZE` scale; a task-group batch with mixed sizes uses `large`.
4. Review profiles and security trigger conditions (effective only when tier 3 is `auto`).

- `auto`: run or not per the "Review Profiles" table and the security trigger conditions; N/A when not triggered.
- `skip`: N/A by default unless a higher-precedence source explicitly requires running.
- `required`: run by default once review is triggered unless a higher-precedence source explicitly skips.

Example wording for tier (2): `Security is always N/A in this repository`, or `Skip PMQA for this task`. Skipped roles are recorded N/A in the delivery notes with the basis. When the user explicitly asks to run a skipped role, the user instruction prevails.

When tier 1 or 2 makes N/A a role that the project policy (`kander policy show`) requires for the batch's scale, first record that decision with `kander decision record` on a member card, then pass its record ID with `--requirement-decision <ROLE>=<id>` or the batch's `requirement_decisions` (`snippets/commands/review.md`); otherwise the server refuses the new batch with `policy_requirement_unmet`.

Example policy requiring PMQA and leaving Security to auto at both scales:

```json
{
  "review_stages": {
    "large": {"PMQA": "required", "Security": "auto"},
    "small": {"PMQA": "required", "Security": "auto"}
  }
}
```

### Combined Review

The configuration's `review_mode.large` and `review_mode.small` are `separate` (the default) or `combined`; view them with `kander config`. Under `combined`, when the batch marks both `PMQA` and `Security` `required`, use `PMQA+Security` for the first round (`snippets/commands/review.md`). Use that scale's `combined_review` Agent, model and effort. When it is configured, differences between the separate role settings do not prevent the combined review. An unset combined group keeps the legacy selection: both separate roles must select the same Agent and the review uses the PMQA model and effort. Card pins and explicit overrides still apply. A Security model or effort pin must agree with the actual invocation after PMQA pins are applied. Run the roles separately when only one applies, when the mode is `separate`, or when the pins prevent combining them.

- The combined review records two ordinary runs, `<run-id>-pmqa` and `<run-id>-security`, in the same batch. Assign, dispose, interpret, aggregate, and close them as two runs; each role keeps its own stage rules, tiers, and conclusion, so `PMQA` must-fix findings and `Security` decisions are handled exactly as in the separate flow.
- It is a first round only. Fix rounds are incremental re-reviews of the role that reported the finding, run on their own with `--previous-run-id <run-id>-pmqa` or `<run-id>-security`.
- A combined report whose role markers are invalid fails both runs; retry with a new run ID, or run the roles separately.
- `review_mode` and `combined_review` are client configuration, never project policy: they control how a first round of two required roles runs.

## Review Profiles

Review profiles decide which roles run in a round and the default content of each role's "Review Focus"; they change neither stage order nor the invocation and isolation of the review entry. For PM, each focus applies only to commitments in the task context.

- The profile is derived from the whitelist entries the task's actual changes hit; the executing agent classifying or downgrading on its own is forbidden. With several hits take the union: each role starts one first round, fixes are incremental re-reviews, and the focus of each entry is merged into "Review Focus".
- The table only suggests role combinations; whether a role actually runs is decided by "Review Stages". Entries formerly annotated "PM exempt" still run `PMQA`.
- Security trigger conditions (in `auto` mode): `Security` runs when the change involves untrusted input, authentication and authorization, credentials, cryptography, network protocols, remote execution, file writes decided by untrusted input, install/update or release integrity. `Security` also runs when the external attack surface is added or substantively changed, when a dedicated security review is being performed, or when the user requests it. `required` overrides these triggers and `skip` still means N/A.
- When the user explicitly requests a review that hits no whitelist entry, select the profile by the scope the user specified; when unspecified, use the feature development profile.

| Whitelist entry             | Roles                | Review focus                                                  |
| --------------------------- | -------------------- | ------------------------------------------------------------- |
| 1 Feature development       | PMQA                 | Contract: requirement completeness, flow closure; quality: regressions, test coverage |
| 1 Bug fix                   | PMQA                 | Contract: fix scope matches root cause, no out-of-scope changes; quality: repro path closed, regression tests |
| 2 Code change over threshold | Classified by content | Assign to the closest other entry; no clear type: feature development profile |
| 3 Security-sensitive        | PMQA + Security      | `THREAT_MODEL` mandatory, not N/A; isolation and permission boundaries, credential handling |
| 4 Contract change           | PMQA                 | Contract: impact surface, doc sync; quality: caller adaptation, compatibility handling |
| 5 Irreversible or cross-data | PMQA                 | Reversibility plan, dry-run or equivalent evidence, state after failed interruption |
| 6 Build/install/release gate | PMQA (+Security)     | Flow completeness, upgrade and rollback paths; Security when release integrity is involved |
| 7 Dependency change         | PMQA (+Security)     | Trusted source, version pinning, license, upstream breaking changes |
| 8 Test removal or loosening | PMQA                 | Check each removal or loosening reason; not masking a known failure |
| 9 Refactor or public module change | PMQA          | Behavioral equivalence: external behavior unchanged, all tests pass unchanged in meaning |

## task context and review context Templates

- Read `snippets/card-content.md` "Scope Content" for `OUT_OF_SCOPE`, for both card-bound and non-kanban task contexts. Reviewer and main agent use those declarations as the review boundary. Record overstepping findings as unresolved and suggest a follow-up card; scope declarations never suppress finding severity.

The task context has six fields; keep all of them, write `N/A` when nothing applies, and never fabricate `USER_DECISIONS` or `ACCEPTANCE_CRITERIA`. When using an absolute spec, pass the full contract including any `DISCUSSION`:

```text
GOAL: <what to change and why>
USER_DECISIONS: <directions and trade-offs the user has explicitly decided>
EXPECTED_OUTCOME: <observable, verifiable state after completion>
ACCEPTANCE_CRITERIA: <keep each confirmed verifiable condition item by item>
THREAT_MODEL: <protected assets, trusted principals and realistic attacker capabilities; write N/A for non-security tasks>
OUT_OF_SCOPE: <scope declarations per snippets/card-content.md "Scope Content">
```

The optional review context for roles in each stage is for evidence and navigation; changing the task context is forbidden:

```text
Fixes included this round: <fixes for findings accepted in earlier rounds; omit in the first round>
Review focus: <(1)(2)(3) itemized, pointing at where the real risk is this round>
Verification records: <commands run and their results, including items that could not be executed and why>
Environment gaps: <actual environment problems affecting verification and substitute evidence; omit if none>
```

When other agents did the implementation, say so in the review context and point out the problems already fixed, so the reviewer re-checks similar half-changed states.

## Conclusions and Failure Handling

- A valid review requires two conditions. First, `PMQA`, as actually run per "Review Stages", has no open must-fix finding: every `blocking`, `high`, or `medium` item is `fixed` with verification or `rejected` with a factual basis, the low-tier scope ground, or the user's quoted decision per `snippets/fix-round.md` "Main Agent Verification Duty". Second, `Security`, as actually run, has a valid conclusion with its findings disposed by the executing agent under the stage-two rules. Roles may pass on different commits per "Carrying Conclusions Forward"; Security-only fixes retain the earlier valid PMQA conclusion, and the final target must descend from every passing commit. Historical `PM`/`QA` and `CSA`/`Hacker` runs on open historical batches follow the same gates. A role exempt per profile or stage policy is recorded N/A in the delivery notes.
- A stage-one blocking, high, or medium finding judged "Unverifiable" counts as not passed: that stage is not released; send it to the user. A user decision not to handle it becomes a `rejected` disposition quoting the decision, kept on the unresolved list; a decision to handle it makes it confirmed.

**Unresolved Items Summary**

- When the loop ends (pass or termination), show the user every unresolved item of this round. The items are: unfixed `low`, `recommend`, and `suggest`; findings rejected or unverifiable; security risks the executing agent retained; roles not completed due to backend failure and roles that provided no `NON-BLOCKING` section. Each item states the source role, tier, problem, impact, and rationale. Reporting only "review passed" or "no blocking issues" is forbidden; when review was skipped for no whitelist hit, the notification rule in "Preconditions and Execution" suffices.
- The delivery notes and, for kanban tasks, the card carry the same items as one-line references per `snippets/card-content.md` "Contract and Records". Findings point at their disposition record. Roles not completed, missing sections, and verification gaps point at the run's sidecar or error log with tier and status `N/A`, or, when no run exists, at the actual command log or `IMPLEMENTATION` record with the note "no run produced". The full text stays in the user report and the review artifacts.
- Round cap: when the same finding is still open after two fix rounds, or a batch has run three fix rounds, stop and report which finding is stuck, what was tried, and numbered options (`1. Accept the current state and record the item as unresolved`, `2. Change the contract`, `3. Continue with one more round`). Never open a further round on your own.
- Review entry argument, authentication, precondition, or local environment errors are corrected first. Only when the same role invocation with correct arguments returns HTTP 5xx or an explicit service unavailable error 3 times in a row is it a persistent backend failure of that reviewer.

**Stage One Backend Failures**

- On a persistent `PMQA` backend failure, never switch reviewer on your own. Keep the branch and worktree, report the failed role, the actual error, and the completed stages, stop integration, and wait for the user to retry, reschedule, or explicitly designate another reviewer. When offering the switch, state its limit per "Reviewer Selection": with no successfully executed run of that role in the batch, only that role is re-run with the new reviewer; otherwise the switch takes effect from the next batch. When that role already has a successfully executed run with open must-fix findings and the reviewer cannot come back, the batch can neither switch reviewer nor close. Say exactly that to the user, with the batch ID, the role, the open finding IDs, and the fix commits awaiting re-review, and wait. How to restore the reviewer or settle those findings is the user's decision, never inferred or worked around. Only when the user changes the whole reviewer set, the review base, or the task context are all stages voided and restarted from stage one.
- A persistent `Security` backend failure does not block the stage-two decision, but a role named `required` in the batch still needs a successful run before the batch can close. Record it as "not completed due to backend failure" in the delivery notes and the report, let the enabled stage-one role decide the semantic conclusion, and wait for the user's retry, reschedule, or reviewer switch. Only a role recorded N/A needs no run. On a historical batch with several security roles, the remaining ones still produce their conclusions under the stage two rules.

## Phase Rules

- Verifying and disposing assigned findings (the main agent's duty, fix rounds): `snippets/fix-round.md`.
- Group-level review, controlled plans and batch closure, and the evidence command JSON: `snippets/orchestrate-review.md`.
