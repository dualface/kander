# Review Rules

These rules decide when a review is triggered, which roles run, and when it has passed. Running one is in `snippets/review-run.md`; the arguments of `kander review` are in `snippets/commands/review.md`. The Git mechanisms for rebase, merge-back, and cleanup mentioned here are in `KANDER-GIT-RULES.md`.

## Reviewer Selection

- Reviewers are the built-in agents plus any configured agent that declares a review template (`args.review` together with `review.*`). The public review entry on all platforms is `kander review` of the global `kander` (per `KANDER-LOADING-RULES.md` "Scope"). How each one is kept read-only: `snippets/reviewer-isolation.md`.
- `PMQA` and `Security` each select a reviewer from the first explicit source by precedence. The sources, highest first, are: the current user instruction; the nearest project `AGENTS.md` or `CLAUDE.md`; the user's global rules; the role configuration of the current scope (read by `kander review`; Codex when no configuration exists). Read rule files required for this judgment if not yet loaded; an unreadable one counts as unspecified.
- A bound card's `REVIEW_<ROLE>_AGENT`/`_MODEL`/`_EFFORT` pins (`snippets/commands/start.md` "Card Pins") are the user's recorded choice for that card. Task-bound `kander review` applies them over the configuration. Every card of one run must pin the role identically (pinned on one and unset on another is a conflict), and a different explicit reviewer fails. To use another reviewer, change the pin through a contract decision first.
- Different roles may use different reviewers. Fix re-runs and conclusion confirmation for one role keep the reviewer selected for that role in the current batch: the incremental chain requires the same reviewer, and closure accepts a successfully executed run outside the selected conclusion chain as a qualifying parallel duplicate in `superseded_runs`, or as a root run the user retired with a decision reference in that same map (`snippets/review-batches.md` "close"). A user-designated switch inside a batch needs no such record while that role has no successfully executed run there (failed runs are bound through `resolved_failures`); after a successful run, the new reviewer's run is a second root run, and the batch closes only with that decision.
- Below, "reviewer" means the one selected for the current role and "review entry" means `kander review` of the global `kander`. "Main agent" is the agent that verifies findings and talks to the user. For a single card, it is the executing agent.

## Review Roles

The only runnable roles are `PMQA` (stage one) and `Security` (stage two), both defaulting to `auto`; "Review Stages" defines the modes. New invocations and two-key batches accept only these two names and their case aliases; the command role `PMQA+Security` of a combined review is not a batch role and records one run of each (`snippets/review-run.md` "Combined Review").

- `PMQA` first checks whether the delivery meets the confirmed commitments in the task context, including explicit performance targets and required implementation constraints. Each PM finding cites the commitment and the observable shortfall. An alternative implementation that satisfies the commitments passes PM acceptance. QA then checks architecture, correctness, regressions, testing, and code quality under "Goals and Boundaries". Finding IDs use the `PMQA-` prefix.
- `Security` first traces untrusted inputs across trust boundaries, then verifies realistic end-to-end exploit chains, reporting each root cause once and stating explicitly when no qualifying vulnerability was found. Finding IDs use the `Security-` prefix.
- Reviewer selection, models, large/small policies, incremental chains, verification, and failure handling apply equally to both roles. Never switch an existing run chain into a different role.
- New plans and batches use exactly the two keys `PMQA` and `Security`, each `required` or `N/A: <reason>`; a later batch appended to a historical four-role plan also uses the two-key form, and each batch freezes its own role set.

## Goals and Boundaries

- Review goal: the plan or user goal is fully and correctly implemented, the flow is closed, and there are no directly related logic holes or regressions. Expanding the task scope is forbidden.
- `PMQA`'s quality portion first checks project architecture, module responsibilities, dependency direction, public boundaries, and integration patterns, then directly related correctness, regressions, testability, and code quality (single responsibility, readability, change locality, coupling and duplication, error and resource handling). For duplicate implementations or bypassed layers, a gate finding cites the explicit architectural boundary violated by the change or demonstrates a concrete defect in ordinary use. QA performs no general performance review; explicit performance acceptance is checked by the contract portion, and an obvious complexity regression introduced by the range with a citable realistic trigger goes to NON-BLOCKING only.
- `PMQA` gate findings are limited to what the task breaks: a commitment of the task context, a behavior that worked at the review base, a behavior that the change adds and that fails in ordinary use, or an explicit architectural boundary or prohibition of the project. A defect whose trigger needs an adverse condition (`snippets/card-content.md` "Adverse Conditions") is a gate finding only when the card contract or a project rules file names that class for the affected behavior, or the change broke handling that existed at the base (a scenario that gave the required result at the base gives a wrong result now); otherwise it is `low`, whatever its likelihood and consequence. Robustness that the card does not name is never added on a review conclusion. Each `PMQA` gate finding records its trigger class, what it breaks, and a closing check (a concrete scenario and its required result); the fix and the incremental re-review are judged by that check. Exhaustively stacked conditions, extreme edge cases, fabricated failures, or low-realism problems are forbidden; stop once the commitments and the changed behavior are covered.
- Only handle problems introduced, aggravated, or masked by this task. Existing problems that are neither do not require fixes, do not block review or integration, and are not sent to the user, unless the user explicitly includes them.
- If a review result requires changing business logic, user flow, or external contracts beyond the user's explicit goal, explain the impact and let the user decide; implementing that change on a review conclusion alone is forbidden.
- For any issue needing a user decision (`KANDER-AGENTS.md` "Rule Wording"), the main agent explains each item in detail (problem, trigger condition, actual impact, suggested handling, the role that raised it) and gives numbered options, marking the one it recommends with its basis and consequence. Abstract options are forbidden. Never lose source attribution when aggregating.
- Runtime environment problems that affect verification credibility, delivery usability, or user data safety are reported explicitly. Unless the change directly introduces, aggravates, or masks them, or the user asks, record them only as a verification fact; judging them alone as blocking, high, or medium is forbidden.

## Preconditions and Execution

- Review triggering uses the nine-entry whitelist and no-silent-skip notice in "Review Stages" (judged by actual changes, never title or labels; an explicit user request enters unconditionally). If the user requests a review before a skipped card completes, run the full flow; a later request is new work.

A standard review has two stages. Whether each role runs is resolved per "Review Stages" and its focus per "Review Profiles"; skipped roles are marked N/A. Stage one is `PMQA`; stage two is `Security` after stage one passes, except that a combined first round runs both at once (`snippets/review-run.md` "Combined Review"). Non-mechanical fixes receive incremental re-review by the role that reported them. Security fixes do not reopen PMQA:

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

- Severity tiers: every role labels its output with the six tiers below. Structured findings require a tier. For a readable report awaiting interpretation, the receiving main agent records the supported tier and its basis through `review interpret`; legacy reports retain `map-legacy`. Never infer no findings from a missing tier or malformed format.

| Tier        | Meaning                                                                                                        | Must fix |
| ----------- | -------------------------------------------------------------------------------------------------------------- | -------- |
| `blocking`  | The primary task outcome does not work, or the change causes data loss, a security failure, or an unusable main flow. Grade gaps in plan steps, acceptance details, or secondary outputs by their trigger and consequence. | Yes      |
| `high`      | Certain failure or regression on a common path, clear trigger                                                  | Yes      |
| `medium`    | Real defect with concrete impact on a path realistic use reaches; for `PMQA`, one that breaks a commitment, a base behavior, an added behavior, or a project boundary, in ordinary use or under a named adverse condition | Yes      |
| `low`       | Real defect needing, for `Security`, stacked conditions, abnormal timing, or corrupted state, or, for `PMQA`, several unusual inputs together or an adverse condition that neither the card contract nor a project rules file names and whose base handling the change did not break; or minor, recoverable consequence | No       |
| `recommend` | Not a defect, but should change per project rules or conventions                                               | No       |
| `suggest`   | Optional improvement; the trade-off is up to the owner                                                         | No       |

- For `PMQA` and historical `QA`, grade inaccurate documentation or comments, dead code, and redundant tests by their demonstrated impact. Gate a finding only for a material consequence. Record minor discrepancies and harmless cleanup as non-blocking when worth reporting. `Security` (and historical `CSA` and `Hacker`) reports only security defects: an item of these three categories enters its report only when it causes or conceals one, graded by that impact. False coverage of a required behavior is a logic defect and needs a test that exercises it. A test that runs the production path and asserts its result is evidence; an argument that some other change could still pass it is `recommend` at most. The regression test of a bug fix is the exception: it must fail at the review base.
- Tiers use the English identifiers above. `blocking`, `high`, `medium` go in the report's `FINDINGS` array; the rest in `NON_BLOCKING`. Both arrays are required for automatic extraction and for a submitted interpretation. A readable report missing the machine format awaits `review interpret` instead of a reviewer rerun. Read the entire report; never treat a missing section as an explicit zero-finding conclusion. Record any missing non-blocking section on the unresolved list.
- Must-fix threshold: in stage one, verified and accepted `blocking`, `high`, and `medium` findings must be fixed. In stage two the executing agent decides as described below. `low`, `recommend`, and `suggest` never require a code change or a re-review, and a role passes with them open. Closure still requires the assigned author's disposition (`fixed`, `deferred`, or `rejected`, each with a basis) for every one of them. A disposition-only round that changes no code does not re-run the reviewer: the author completes it with `move review` on the unchanged delivery SHA. The default disposition of a stage-one non-blocking item is `deferred` with its basis. Fix one in this card only when the fix changes no production logic, the user asks for it, the item reports a defect that a fix of this card introduced in ordinary use, or the item carries `[present-at-reviewed]` and shows that a commitment of the card fails in ordinary use: a fix that changes production logic makes the role that reported it incrementally re-review the repair range. In a mechanical-only round, defer non-blocking items or treat the round as requiring incremental re-review; never include their fixes in a range intended for closure on mechanical evidence alone. Non-blocking items stay on the card's unresolved list with the author's disposition for the next delivery or a follow-up card.
- In stage two, the executing agent verifies every assigned Security finding (including historical CSA/Hacker findings) and decides whether to address it within the task contract. For a gate finding, fix and verify it, reject it on documented factual or scope grounds, or record the residual risk as `waived` with policy `accepted-risk`. Give the evidence, impact, and reason for leaving a risk unresolved. If verification is incomplete, identify the missing evidence and account for the uncertainty in the decision. Report retained risks in the delivery notes. The decision requires no user reply. Apply the ordinary non-blocking dispositions to the other tiers.

## Review Stages

When no role runs a reviewer, use `snippets/review-not-applicable.md#Standalone Cards`. If the automatic operation refuses, inspect the refusal and follow `snippets/review-not-applicable.md#Manual Path`.

Review triggers only on an explicit user request or a whitelist hit (actual changes and user wording, never title or labels): (1) feature/bug fix; (2) >1 code file or >10 added+deleted lines in `git diff --numstat <base>..<commit>` (code files only, excluding `*.md`/`*.markdown`/binaries); (3) security-sensitive (auth, credentials, crypto, permissions, sandbox/isolation); (4) external contract (CLI, config, persisted data, network/plugin APIs); (5) irreversible or cross-data operations; (6) build, install, release, CI, or review gate; (7) dependency changes; (8) test removal/loosening; (9) public-module delete/rename or cross-module refactor.

Once triggered, `review_stages.<large|small>` (`kander config`; legacy flat `{role: mode}` applies to both; missing defaults to `auto`) sets `auto`, `self`, `skip`, or `required` for `PMQA` and `Security`. Resolve each role by first explicit match:
1. Current user instruction.
2. Nearest `AGENTS.md`/`CLAUDE.md`; else user global rules.
3. `review_stages` for this card's `SIZE` scale.
4. "Review Profiles" and security trigger conditions (only when tier 3 is `auto` or `self`).

- `auto`: per "Review Profiles" and security triggers; N/A when untriggered.
- `self`: applies like `auto`, but the executing agent reviews its own delivery instead of running a reviewer. Read `snippets/self-review.md` before the plan is opened or skipped; the self-review keeps the stage order, and the plan records the role N/A.
- `skip`: N/A unless a higher tier explicitly requires it.
- `required`: runs once triggered unless a higher tier explicitly skips it.

Record skipped roles N/A in delivery notes with basis. When tier 1 or 2 marks N/A a role required by project policy (`kander project policy show`), record that decision with `kander decision record` on a member card first and pass `--requirement-decision <ROLE>=<id>` or `requirement_decisions` (`snippets/commands/review.md`), else the server refuses with `policy_requirement_unmet`.

## Review Profiles

Review profiles decide which roles run in a round and the default content of each role's "Review Focus"; they change neither stage order nor the invocation and isolation of the review entry. For PM, each focus applies only to commitments in the task context. For `PMQA`, a focus that names an adverse condition (state after a failed interruption, upgrade and rollback paths, compatibility handling) applies only when the card contract or a project rules file names that class.

- The profile is derived from the whitelist entries the task's actual changes hit; the executing agent classifying or downgrading on its own is forbidden. With several hits take the union: each role starts one first round, fixes are incremental re-reviews, and the focus of each entry is merged into "Review Focus".
- The table only suggests role combinations; whether a role actually runs is decided by "Review Stages". Entries formerly annotated "PM exempt" still run `PMQA`.
- Security trigger conditions (in `auto` and `self` mode): `Security` runs when the change involves untrusted input, authentication and authorization, credentials, cryptography, network protocols, remote execution, file writes decided by untrusted input, install/update or release integrity. `Security` also runs when the external attack surface is added or substantively changed, when a dedicated security review is being performed, or when the user requests it. `required` overrides these triggers and `skip` still means N/A.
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

## Conclusions and Failure Handling

- A valid review requires two conditions. First, `PMQA`, as actually run per "Review Stages", has no open must-fix finding: every `blocking`, `high`, or `medium` item is `fixed` with verification or `rejected` with a factual basis, a scope ground, or the user's quoted decision per `snippets/fix-round.md` "Main Agent Verification Duty". Second, `Security`, as actually run, has a valid conclusion with its findings disposed by the executing agent under the stage-two rules. Roles may pass on different commits per `snippets/review-run.md` "Carrying Conclusions Forward"; Security-only fixes retain the earlier valid PMQA conclusion, and the final target must descend from every passing commit. Historical `PM`/`QA` and `CSA`/`Hacker` runs on open historical batches follow the same gates. A role exempt per profile or stage policy is recorded N/A in the delivery notes.
- A stage-one blocking, high, or medium finding judged "Unverifiable" counts as not passed: that stage is not released; it needs a user decision. A user decision not to handle it becomes a `rejected` disposition quoting the decision, kept on the unresolved list; a decision to handle it makes it confirmed.
- Round cap: when the same finding is still open after two fix rounds, or a batch has run three fix rounds, stop and report which finding is stuck, what was tried, and numbered options (`1. Accept the current state and record the item as unresolved`, `2. Change the contract`, `3. Continue with one more round`), marking the one you recommend with its basis. Recommend option 1 unless an open stage-one finding is `blocking` or `high`. For such a finding, recommend option 3 when its next fix is a bounded change that you can name; otherwise recommend option 2. With option 1, suggest a follow-up card for what stays open. Never open a further round on your own: the next step needs a user decision (`KANDER-AGENTS.md` "Rule Wording").
- Review entry argument, authentication, precondition, or local environment errors are corrected first. Only when the same role invocation with correct arguments returns HTTP 5xx or an explicit service unavailable error 3 times in a row is it a persistent backend failure of that reviewer.

## Unresolved Items Summary

- When the loop ends (pass or termination), show the user every unresolved item of this round. The items are: unfixed `low`, `recommend`, and `suggest`; findings rejected or unverifiable; security risks the executing agent retained; roles not completed due to backend failure and roles that provided no `NON-BLOCKING` section. Each item states the source role, tier, problem, impact, and rationale. Reporting only "review passed" or "no blocking issues" is forbidden; when review was skipped for no whitelist hit, the notification rule in "Review Stages" suffices.
- The delivery notes and, for kanban tasks, the card carry the same items as one-line references per `snippets/execute-core.md` "Card Records". Findings point at their disposition record. Roles not completed, missing sections, and verification gaps point at the run's sidecar or error log with tier and status `N/A`, or, when no run exists, at the actual command log or `IMPLEMENTATION` record with the note "no run produced". The full text stays in the user report and the review artifacts.

## Phase Rules

- Verifying and disposing assigned findings (the main agent's duty, fix rounds): `snippets/fix-round.md`.
- Running a reviewer, the review base, incremental rounds, report files, and a reviewer that cannot run: `snippets/review-run.md`.
- Closing `documentation`, `dead-code`, or `redundant-test` findings without a reviewer re-run: `snippets/review-mechanical.md`.
- Refused evidence commands, members that leave, and historical four-role batches: `snippets/review-recovery.md`.
