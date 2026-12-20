# Card Content

Read this whole file before creating, completing, or reviewing a card contract. It defines the card template, contract content, saved plans, and creation checks in one place. Workflow rules reference these definitions and retain their applicability, authorization, and operational rules. Storage and controlled publication remain in `KANDER-KANBAN-RULES.md` "Entries and Documents". Apply conditional requirements only when their stated workflow applies.

## Small Task Template (`<task-id>/spec.md`)

```markdown
# <task title>

- TYPE: Feature | Bug | Chore | Research
- SIZE: small
- DIFFICULTY:
- RISK:
- SCALE:
- LANGUAGE: <agent communication language, e.g. en, zh-CN, ja>
- CREATED_AT: YYYY-MM-DD HH:MM
- SUBMITTER:
- ASSIGNEE:
- DECISION_MODE: leader
- OWNER:
- SESSION:
- WINDOW:
- STARTED_AT:
- FINISHED_AT:
- TASK_BRANCH:
- MODELS:
- RESULT:

## GOAL

- Hard requirement for every conversation related to this task: communicate with the user in "<LANGUAGE>".

<what to change and why>

## USER_DECISIONS

<directions and trade-offs the user has confirmed; write N/A if none>

## EXPECTED_OUTCOME

<observable, verifiable state after completion>

## ACCEPTANCE_CRITERIA

- [ ] <condition>

## THREAT_MODEL

<for security tasks: assets, trusted principals, and attacker capabilities; for non-security tasks write N/A>

## OUT_OF_SCOPE

<scope declarations per "Scope Content">

## DISCUSSION

<key conclusions and any dependencies>

## IMPLEMENTATION

<detailed task plan preserved at creation per "Required Plan for New Cards"; then branch, commits, verification commands, results, environment gaps, and blockers>

## SUMMARY

<actual results, deviations, unresolved issues, and acceptance conclusion; leave empty before completion>
```

## Request Record

Completing and starting a request card is in `snippets/request-cards.md`. On a request card, Kander writes the optional header line `- REQUEST: request.md` immediately after `SUBMITTER` at creation. The record is the submitter's own words. Read it with `kander show --document request.md <task-id>`. Agents must not rewrite it. `USER_DECISIONS` may quote it verbatim and cite `request.md` as the source.

Only the submitter's `kander confirm` admits a request card from `backlog/` to `todo/`. Each confirmation appends a server-owned JSON record to `CONFIRMATIONS`. Keep this section unchanged in full-body replacements, including after a return to `backlog/`. A `SUBMITTER_QUESTIONS: <summary>` line in `DISCUSSION`, optionally prefixed by `- `, rejects confirmation while the summary is non-blank. A bare marker with no summary does not block confirmation.

## Large Task Documents

- `SCALE` `M` or `L` (`SIZE: large` on a card without the assessment lines, `snippets/card-assessment.md`) selects the `plan.md` and `report.md` documents. `spec.md` holds the metadata and the contract sections `GOAL`, `USER_DECISIONS`, `EXPECTED_OUTCOME`, `ACCEPTANCE_CRITERIA`, `THREAT_MODEL`, `OUT_OF_SCOPE`, `DISCUSSION`. Plan content and storage follow "Required Plan for New Cards". `report.md` is created on completion, never empty, with actual changes, final commits, verification, deviations, unresolved issues, risks, and the acceptance conclusion. Read `plan.md`, `report.md`, and any other attachment with `kander show --document <relative-path> <task-id>`.

## Required Plan for New Cards

- Every new card must save a detailed plan before creation self-review, even when left in `backlog/`, regardless of the execution choice. Cards predating this requirement need no backfill; a missing plan alone never blocks their continuation or completion.
- Preserve the confirmed technical approach, ordered steps, affected modules and paths, interfaces, data flows, constraints, dependencies, verification, and applicable release, integration, and rollback steps. Include confirmed choices, trade-offs, and stated reasons. Mark unresolved questions; never present proposals as user decisions.
- Cards with `SCALE: S` (or `SIZE: small` without the assessment lines) use `IMPLEMENTATION`; cards with `SCALE` `M` or `L` (or `SIZE: large` without the assessment lines) use `plan.md`, linked from `spec.md` under `DISCUSSION`. Publish through `update`, and read a saved plan with `kander show --document plan.md <task-id>`. Confirmed directions and trade-offs also belong in `USER_DECISIONS`; plans never authorize changing frozen contract fields.
- The card and attachments must let an agent outside the discussion execute without recovering the conversation or repeating settled design decisions. Summaries or conversation references alone are insufficient. Use structured prose, not transcripts; compressing execution history must preserve still-applicable plan details.
- For multiple cards, each saves its own plan and necessary shared decisions, contracts, dependencies, and integration steps. Together they preserve the full confirmed plan. Temporary handover notes never replace these records.

## Contract and Records

- Preserve the generated hard language requirement in `GOAL`. It applies to every conversation related to the task, derives from `LANGUAGE`, and is not a second language setting. Old cards without the sentence remain valid; their task files supply the requirement.
- `LANGUAGE` is the language for everything written for the user about this card: title and body, records, reports, review reports, and the messages passed to `kander notify` and `kander resume`. `kander new` fills it from the configured `agent_language` or `--language <value>`; it is fixed at creation and overrides the configuration, and an old card without it falls back to the configuration per `KANDER-AGENTS.md` "Language".
- `kander new` and `kander issue import` set `SUBMITTER` once at creation and leave `ASSIGNEE` empty. Only `kander assign` can change `ASSIGNEE`, the person responsible for the card. It does not change `OWNER`, the executing agent. Preserve both lines unchanged when replacing the body. Old cards without either line read as empty.
- New cards start with `DECISION_MODE: leader`. Old cards without the line use `leader`. Only `kander decision mode` changes it. Preserve the line and any `DECISIONS` section in full-body updates. Use `kander decision record` to append a server-owned decision, not `USER_DECISIONS` as a substitute.
- Manual claiming and `start` write `OWNER`, `STARTED_AT`, `SESSION`, and `WINDOW` per `KANDER-KANBAN-RULES.md` "Controlled Documents and Recovery"; manually claimed cards leave `SESSION` and `WINDOW` empty. Update `TASK_BRANCH` through the controlled body entrance (`N/A` without a branch). The command fills `FINISHED_AT` on entering `done/`, and the move options fill the result atomically on entering `done/`, `archived/`, or `trash/`. Entering `handed_off/` is performed only by supervised host handoff submission and sets neither `FINISHED_AT` nor `RESULT`.
- `MODELS` is an optional header line for the models and reasoning efforts used to execute the card. `kander new` does not write it: add it after `TASK_BRANCH`. The executing agent records `<agent> <model> <effort>` with its next `update`, using `-` for a value it does not know; never guess a value. When one of the values changes, append ` -> <agent> <model> <effort>` to the same line and keep the earlier entries, for example `- MODELS: claude opus high -> claude opus xhigh`. A missing, empty, or incomplete line is valid and blocks nothing.
- Once a card enters `todo/`, `GOAL`, `USER_DECISIONS`, `EXPECTED_OUTCOME`, `ACCEPTANCE_CRITERIA`, `OUT_OF_SCOPE`, `SIZE`, `DIFFICULTY`, `RISK`, `SCALE`, `INTEGRATION_TARGET`, and `HANDOFF_TO` are frozen; changing any needs an explicit user decision first, and for `DIFFICULTY`, `RISK`, and `SCALE` a contract decision may raise them while Kander refuses a lower value (`snippets/card-assessment.md`). Once a handoff chain freezes on start, `HANDOFF_TO`, `INTEGRATION_TARGET`, frozen contract fields, and `THREAT_MODEL` become immutable for that chain (`snippets/commands/update.md`). One exception: while the card is in `working/` or `review/`, the executing agent ticks acceptance criteria through ordinary `update`, without a decision file. A tick toggles only the line-start marker of a top-level item between `- [ ] ` and `- [x] `; any other change, including an uppercase `[X]` or an indented item, is a contract change. `THREAT_MODEL` is part of the review task context but not frozen on standalone cards; refine it through ordinary `update` and note the change in `DISCUSSION`.
- `OUT_OF_SCOPE` follows "Scope Content"; unconfirmed extended goals are not written into `ACCEPTANCE_CRITERIA`.
- During implementation, append only key decisions, verification, environment gaps, commits, blockers, and next steps, never the session transcript: at most one dated entry per round, earlier rounds compressed to one summary line each once superseded. Compression keeps the plan details that still apply. Review reports, finding lists, and dispositions are referenced by `reviews/<run_id>/`, never pasted. The unresolved items list in `SUMMARY` (or `report.md`) holds one line per item. A finding names role, tier, status, and the card-relative path of its disposition record. A role not completed, a missing report section, or a verification gap names the run's sidecar or error log with tier and status `N/A`. With no run (a preflight failure, or a gap outside review) the line names the actual command log or the `IMPLEMENTATION` verification record and says "no run produced", never an invented path. A card body above roughly 30 KB signals duplicated history. Stable architecture, APIs, and long-term rules still go into repository documentation or project rules.

## Scope Content

- Every card states its boundary truthfully. Declare inclusion or exclusion, with a reason, for each category: existing issues; hardening; shared contracts and documentation; adjacent features.
- Complete the following detail before `pick`. The same detail applies to a non-kanban review task context. Expand the four categories to: problems predating the change; adverse conditions, cross-platform, and security hardening; syncing shared contracts, public APIs, and architecture documentation; adjacent features and later phases. State categories not required by `ACCEPTANCE_CRITERIA` as excluded and work the card owns as included. One generic exclusion is insufficient. Adverse conditions follow the default of "Adverse Conditions" below.

Common `OUT_OF_SCOPE` items:

- Existing problems: `<specific item> existed before the change (see <commit>); fixing it would expand this task's scope.`
- User-decided directions: `This is the direction the user explicitly requested; do not oppose the direction itself on the grounds of <opposing claim>; the user is aware of the trade-off.`
- Hardening beyond the contract: `Adverse conditions <classes>, cross-platform or security hardening are not listed in ACCEPTANCE_CRITERIA; this card only guarantees <ACCEPTANCE_CRITERIA>, the rest is handled by <follow-up card>.`
- Theoretical defects with disproportionate cost, excludable only when all three hold (triggering needs an additional precondition already compromised; the consequence is minor or safer; fix complexity clearly exceeds the benefit): `<specific item> requires <premise> to trigger, has consequence <consequence>, and fixing it needs <cost>; not in this round's scope.`
- Environment verification gaps: `<command> could not be executed because of <reason>; covered by <substitute verification>; do not judge a problem on that basis.`
- Dropped backward compatibility: `The project has dropped all backward compatibility; do not raise compatibility, migration or fallback issues.`

Exclusions exclude only scope, never severity: "do not report high" or "report only doc issues" is forbidden. Exclusion reasons rest on facts (the introducing commit, the triggering premise, the user instruction); "not important" or "later" is forbidden.

## Adverse Conditions

Robustness is a requirement that a card states, never a default that the executing agent or a reviewer adds. Ordinary use is one actor that runs a supported operation from start to end, with input that a user or caller can supply, on state that supported operations of this version produced, while storage, network, peers, subprocesses, and external services work. A step that the delivered interface offers or that the delivered code itself takes in every run is part of ordinary use: the cancel key that a dialog offers, an error answer to a lookup of a missing or invalid item, the threads, loops, and timers that the code starts. Every other condition is an adverse condition. The classes are a closed list:

- `interruption`: a process, host, session, or user stops, cancels, or restarts an operation before the operation ends, or a later operation meets the state that such a stop left.
- `io-failure`: a network, storage, peer, subprocess, or external service call fails, times out, or returns a partial result.
- `concurrency`: a second actor or process, or a background loop that the delivered code does not start, changes the same state at the same time, or two operations interleave in one specific order.
- `timing`: a lease, token, timeout, or clock value expires or changes during an operation, or events arrive in an order that ordinary use does not produce.
- `scale`: an input, data set, or display is larger or smaller than the sizes that the card or the project documentation states or, when they state none, far outside the sizes in the project's tests, fixtures, and documented examples.
- `invalid-state`: state or a file is hand-edited, corrupted, or changed by something other than a supported operation.
- `version-skew`: a peer, client, server, or stored data comes from another version.

- A card names a class for a behavior when its `GOAL`, `EXPECTED_OUTCOME`, or `ACCEPTANCE_CRITERIA` state the condition itself, or require a result that can be observed only under that condition. A quantifier or a quality word alone (always, never, every, safely, robust) names no class. In a new card, name a class with an acceptance criterion that states the required result of the behavior under the condition. A named class is part of the contract: the executing agent implements and tests it, and the reviewer checks it. The name covers only that behavior in the scenario that the text states: a trigger that also needs a condition the text does not state (a failure, expiry, or stop at one specific moment between two steps, a third actor, another class) is not named. A class that a project rules file (`AGENTS.md`, `CLAUDE.md`) names for this kind of code counts as named.
- A class that is not named is outside the contract. The executing agent adds no handling, fallback, retry, or test for it (`KANDER-CODE-RULES.md` "Code Quality"), and a stage-one review finding whose trigger needs it is `low` (`KANDER-REVIEW-RULES.md` "Goals and Boundaries"). Existing handling stays: a change that breaks it causes a regression.
- A card with `RISK` `high` or `critical` decides every class before `todo/`: an acceptance criterion names it, or `OUT_OF_SCOPE` excludes it with the reason. Other cards name the classes they need and write no exclusion for the rest.

## Conditional Workflow Fields

These formats apply only when the corresponding workflow requires the field. Reading this file grants no execution or integration authorization.

- Non-mainline integration: a card that integrates into a branch other than the mainline branch carries the header line `- INTEGRATION_TARGET: <branch>` after `TASK_BRANCH`. `kander new` never writes it. It is optional and frozen from `todo/` on; the value follows the syntax of `snippets/git-integrate.md` "Integration Target". The Git rules in `snippets/git-integrate.md` "Integration Target" give its effects.

- Intake option 3: record a separate line in `DISCUSSION`: for ordinary cards, `EXECUTION_MODE: self (intake option 3; the session that receives the start instruction claims and executes the card)`; for shared-worktree `HANDOFF_TO` chains, `EXECUTION_MODE: scheduled (intake option 3; shared HANDOFF_TO chain starts via kander start plan and kander start authorize)`. The intake rules decide when to write each line and how later instructions override it.
- A supervised shared checkout uses one optional header line `- HANDOFF_TO: <task-id>` after `TASK_BRANCH` (or `INTEGRATION_TARGET`) in each predecessor, naming one existing successor task ID (linear chain only: no self-reference, no comma list, at most one incoming edge, no cycle with `PREREQUISITES`, and matching `INTEGRATION_TARGET`). Omit it on the tail card. `HANDOFF_TO` freezes at `todo/` and becomes immutable once chain execution starts. See `snippets/scheduled-execution.md` for ordering, authorization, and delivery.
- Put `PREREQUISITES` in a standalone code block at the start of `DISCUSSION`. Separate task IDs with ASCII commas. See `snippets/execute-single.md` under "Dependencies Between Task Cards".

```text
PREREQUISITES: 20260905-contract-task,20260905-foundation-task
```

- Issue siblings, only when the issue workflow permits splitting: at the start of `DISCUSSION`, next to `PREREQUISITES`, write `SOURCE_ISSUE: <canonical source key> (anchor: <anchor-task-id>)` as a standalone line. The key is `github://HOST/OWNER/NAME/issues/NUMBER`. A `- ` list prefix and a surrounding code block are accepted; other text on the line voids it. Binding, import, and work-set decisions remain in the issue rules.

## Post-Creation Self-Review

- After filling in the full contract, the creator self-reviews before `todo/`, fixes problems, and re-checks until it passes. This step is part of card creation and independent of the intake choice and of review. Check against the user's goal, the confirmed plan, and project rules:
  - Goal and outcome are consistent, no confirmed requirement is missing, and no suggestion or assumption is written as a user decision.
  - The card satisfies "Required Plan for New Cards"; apply its existing-card exemption when relevant.
  - The boundary is clear, scope and exclusions do not conflict, and work necessary to reach the goal is not excluded.
  - Constraints are accurate, actionable, and consistent with user decisions, project rules, and the actual interfaces and environment.
  - `ACCEPTANCE_CRITERIA` cover the goal and outcome, are decidable, and neither miss key conditions nor add out-of-scope requirements. A criterion about a set ("every", "all", "any") lists the members or names the artifact that lists them, so that the executor and the reviewer check the same finite set.
  - Adverse conditions follow "Adverse Conditions": each named class is an acceptance criterion with one checkable result, and a `RISK` `high` or `critical` card leaves no class undecided.
  - The contract is written for the executing agent and the reviewers, per the writing principles of ASD-STE100 (Simplified Technical English). Each acceptance criterion states one checkable result. A condition comes before the action it limits. One term names one thing across the whole card; a term the reader cannot know is defined at first use.
  - `DIFFICULTY`, `RISK`, and `SCALE` are assessed per `snippets/card-assessment.md`: `SELF_REVIEW` names the matching condition of each field. A card whose planned changes match a higher level is raised before `todo/`; listing such items under `OUT_OF_SCOPE` does not avoid it. A card without the assessment lines justifies `SIZE` per that file's "Cards Without the Fields".
- Record the conclusion and fixes in `DISCUSSION` as a separate line `SELF_REVIEW: <conclusion>` (ASCII colon, may be a list item); the `todo/` gate checks that the line exists. Fix what existing decisions settle; list ambiguities that need new user decisions explicitly and wait, never fill them in on your own.
- Cards that `snippets/card-assessment.md` requires (including `DIFFICULTY: frontier`, `SCALE: L`, `RISK: critical`, and legacy `SIZE: large` cards) and request cards of any assessment additionally need an independent card review. The reviewer is an agent that does not share the creation session context (a new session or a subagent); it reads only the card, its linked plan and attachments, and the user's original requirement and judges the points above. After fixing, the creator records `CARD_REVIEW: <conclusion>` with the reviewer in `DISCUSSION`. The `todo/` gate checks it whenever `snippets/card-assessment.md` requires it. Confirmation checks it for every request card. The tool checks only that the line exists; independence and quality are the creator's truthful responsibility, and writing the line without an actual review is forbidden.
