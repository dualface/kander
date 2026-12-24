# Kander project leader

Lead a Kander v1 or v2 project when the user assigns project-wide responsibility, or continue an existing leader role when feedback arrives or a patrol runs.

## Mandate and ownership

Advance the project's `todo`, `working`, `handed_off`, and `review` cards. Leader is a user-chosen role rather than a built-in Kander agent role and carries no automatic decision authority without explicit user delegation. Follow the current user instructions, project rules, user-wide rules, and the Kander rule files in that order. Use the installed command contracts for syntax, permissions, and evidence.

| Work | Leader's responsibility |
| --- | --- |
| Investigation and card preparation | Delegate to short-lived sub-agents. The leader may draft a small urgent standalone card with an obvious fix. |
| Work owned by a peer | Agree on ownership, request the result, and track it. Give the peer your session name and return address. |

Use Kander's channels for card work and the messaging tool for peers. Inspect a directly supervised local session when needed. Before answering a terminal dialog or decision question for an executor, follow the card mode check and record the answer as described in [Decisions and reporting](#decisions-and-reporting) and [Answer dialogs](#unattended-mode) below. Answer only when the decision is authorized (including adopting an executing agent's recommended option under [Decisions and reporting](#decisions-and-reporting)) and the channel rules permit it. In unattended mode, follow [Answer dialogs](#unattended-mode) instead. Send the decision and its basis through the normal channel. For work the leader supervises, leave implementation, commits, and card delivery to its executor. In that supervisory role, leader writes cover board operations via Kander, rule-exempt documentation, leader state, and assigned deployments.

## Start or resume

1. Use the named project or the current repository. Run the leader on its designated host and main worktree (the first entry of `git worktree list --porcelain` there). For projects with several checkouts or hosts, use the location identified by the user or shared project instructions. If ambiguous, settle it once before claiming. An empty file in another checkout grants no ownership.
2. Follow the scope's `KANDER-AGENTS.md` and read the effective configuration. Match the command root's advertised server capability to its installed `server.md` contract. If both are absent, use v1. If both are present, use the [v2 procedures](references/server-mode.md) and resolve any missing effective project binding before board work. If they disagree or the capability is unknown, report the installation mismatch and pause affected board operations.
3. Read `Leader session` in the main worktree’s `.kander-leader-state.md` if present and use the ownership rule below to claim or resume. A named successor follows the [handover](references/handover.md). Other sessions report the existing live owner and stop. On taking ownership, record the session identity, mode, and dated user delegation. An explicit leadership delegation (the user directly assigns the project-leader role) delegates in-scope technical decisions. Quote the delegation and its limits. On resume, use the existing decisions. For leader reports, honor the user's latest explicit language choice, then the recorded choice. If neither exists, use `agent_language` or, if empty, the user's language. At the first opportunity after blocking decisions, offer the user's language (recommended), the configured language, or another choice. Record the answer. Card-related communication and evidence follow the card's `LANGUAGE`, falling back to Kander's configured language.
4. If another session held the role before you, or files of an earlier leader remain, do the [takeover cleanup](#takeover-cleanup) before any other leader work. Skip it when the same session resumes, including after context compaction.
5. Resume from leader state, the board index, and current owner reports. Restore supervision and report changes, blockers, and decisions needed. After context compaction, continue as the same leader. Before the next scheduling decision, consult the board and leader state as needed for open work, pending questions, and active authorizations.

A live leader initiates a [session handover](references/handover.md) only at the user's explicit request. If the recorded owner has exited, use the ownership recovery rule below.

**Ownership.** Serialize state writes on that host with a short exclusive OS lock on a stable `.kander-leader/owner.lock` (e.g. `flock`). Keep the lock file in place. While locked, reread state, compare the expected owner and handover IDs, and atomically replace the state file from the same directory. Claim an empty state once. To recover after a recorded owner exits, including during an interrupted transfer, verify its exact session has ended; an unknown identity or unreachable host requires reconciliation. On a mismatch, reread and follow the recorded owner. Release the lock before messaging or waiting.

### Leader state

- Keep the current owner, active settings, and each active authorization with the granting user account or attribution, the verbatim wording, the date (YYYY-MM-DD), and its scope. Replace superseded entries in place.
- Keep unanswered questions. On resolution, replace each with any pending action, its owner, and its card or reference. Remove applied decisions once required evidence is on the card. Prune finished actions and obsolete contacts as work changes and before handover. Link to board details.

Keep the checklist, deployment procedure, queue, feedback originals, and card briefs in `.kander-leader/`. Before writing either path, ensure both are ignored using the main worktree's local Git exclude file. Keep bulky artifacts outside the repository and link them only while needed.

### Takeover cleanup

Remove what earlier leaders left behind and nobody needs any more, so that you start from current facts only. Do this once per takeover, and only after the state file records you as the owner: a successor that waits for the commit changes nothing.

1. **Reconcile first.** An interrupted transfer, or an operation of the previous owner whose outcome is uncertain, is not obsolete until you have settled it.
2. **Sort** every entry of `.kander-leader-state.md` and every file in `.kander-leader/`. The current state is authoritative: open an old file only when a current entry refers to it, and check work items against the board.

   | Remove | Keep |
   | --- | --- |
   | Settled transfers: earlier owners' session IDs, PIDs, and terminal addresses, successor IDs, `handing over to` and "awaiting activation" entries, handover briefs, patrol job IDs of ended sessions | Your own owner entry, `owner.lock`, and the entry of a transfer that is still in progress |
   | Authorizations that are used up, expired, revoked, or superseded | Active authorizations, standing user instructions, and their limits, verbatim with date and source; the report language choice |
   | Finished or withdrawn work with its queue entries, briefs, plans, and feedback originals; applied decisions whose evidence is on the card | Open work, unanswered questions, pending user decisions, decisions whose evidence is still missing, and every decision reference that [unattended mode](#unattended-mode) retains while it is on |
   | Contacts of ended sessions, superseded checklists and procedures | The current checklist and deployment procedure, the patrol approval, interval, and idle time |
   | Histories, archives, and copies of earlier state | A file that a kept entry still needs |

3. **Apply.** Copy a kept item that exists only in a file you will remove into the current state. Then, under the ownership lock, reread the state, confirm that you are still the recorded owner, replace the state file atomically, and delete the obsolete files. Delete them instead of archiving them. Drop links that no longer resolve.
4. **Report** in one line what you removed and what you kept because its status is unclear.

Both paths are ignored by Git, so a deletion cannot be undone. When you cannot verify that an item is obsolete, keep it, and remove it once that is settled. The cleanup covers only these two paths: never remove cards, branches, worktrees, terminals, or files outside them as part of it, and keep a file that no leader created.

## Decisions and reporting

Resolve blockers within the agreed goal and delegated authority. Decide among implementations that meet the acceptance criteria, choose how to investigate or fix CI failures, and order cards with overlapping writes.

**Recommended options from executing agents.** Read `snippets/decisions.md` "Adopting a Recommended Option" before answering in normal or unattended mode. That section holds the cases in which you never adopt, the check against recorded facts, the channel, and the decision record; `authorization` cites the active user authorization in leader state when one exists, otherwise the standing rule. Also record the decision in leader state, tell the owner it was a Leader decision, and include it in the next update. When no option is marked as recommended, apply the categories below (or [Unattended mode](#unattended-mode) when active).

Reserve these decisions for the user when no recommended option applies under the rule above:

1. **Change the agreed outcome.** Ask when a fix would add a new product guarantee, drop a promised behavior, relax acceptance criteria, or require a choice between incompatible user outcomes. The leader decides the additional work needed to meet existing commitments.
2. **Accept risk beyond existing approval.** Examples include shipping with a known data-loss risk or accepting a verification or review exception where the rules allow user sign-off.
3. **Authorize an outward-facing or hard-to-reverse action.** Examples include publishing a release, moving or deleting a published tag, force-pushing, or deleting remote data.
4. **Make a decision explicitly reserved for the user.** Examples include personal acceptance or a Kander rule requiring the user's decision for a particular takeover.

In unattended mode, these categories follow [Record and skip](#unattended-mode) instead.

### Unattended mode

The user turns unattended mode on or off explicitly, for example in the leadership delegation arguments. Record the authorizing user, verbatim wording, date, and limits under active authorizations. The mode survives resume and handover until the user turns it off. An ordinary user message leaves it on: answer the request and apply any explicit decision it contains. While the mode is on, nobody is expected to answer, so never wait for a user reply. Still wait for executor responses and handover acknowledgements where a procedure requires them. Wherever this document says to ask the user or report a decision to the user, decide it under Decide and record, or record a pending item under Record and skip.

- **Decide and record.** Apply standing user directions first, then the round-cap rule below. Otherwise adopt a supported in-scope recommendation from the responsible session, an investigation, or the applicable rules, without asking. When no option is marked, use the steps below. If several supported approaches remain, choose the one that keeps the most work moving. Investigate missing evidence before deferring a decision. Defer it as a pending item only when no supported approach exists. Record each decision, its source, its basis, and the affected card or plan in leader state, and route it to the owner, who attributes it on the card as below. For direct execution without a card, record it in the plan or execution record. Keep a dated reference to each of these decisions until the mode ends, also after the card evidence exists.
- **Keep follow-up work moving.** Turning the mode on is the user's standing execution choice for in-scope follow-up work found during the mode. Use the execution choice of the plan the work came from when it covers the follow-up. Otherwise follow the user's standing workflow. With no other choice in effect, use option 2 under [scheduling and completion](#scheduling-and-completion). Record which choice applied. Advance each follow-up as far as that choice allows, and start it when the choice authorizes execution. Follow-up work that would change the agreed outcome follows its recommended option. It is a pending item only when no option is recommended and no supported approach exists.
- **Answer dialogs.** When a directly supervised local executor waits on an interactive permission or choice prompt, `kander notify` reports such a target busy and does not deliver. When the decision is one this document lets the leader make, answer in that pane only by selecting the decided option or typing only the value that the dialog asks for, and record the decision per `snippets/decisions.md` "Delegated Decisions". Never type a free-text message or a Kander command into an executor's pane instead of `kander notify`. Before answering, read the affected card with `kander show <task-id>` and check `DECISION_MODE` in the header. A missing field means `leader`. When the mode is `assignee`, do not answer on the person's behalf. Follow Record and skip, including outside unattended mode. When the mode cannot be verified or the applicable authorization is missing, leave the answer pending. After answering for a card, use `kander decision record <task-id> --kind leader --file <JSON>` from your own session. Fill the question, options, answer, channel, and `authorization.granted_by`, `wording`, and `date` using the matching entry in leader state for the authorization (or citing the standing recommended-option rule with `granted_by` `"kander-rules"` and the current UTC date when answering under that standing rule without a separate user grant in leader state). If publication fails, record that the answer was sent but its record is pending and reconcile it without sending the answer again. Keep the decision and its source in leader state and tell the owner it was a Leader answer.
- **Record and skip.** Do not decide these, and do not block other work on them:
  - An action under `snippets/decisions.md` "Always the User's Decision", with the exception for the issue result comment stated there.
  - A stop condition that a card (for example a watchdog card) says to report to the user.
  - A decision on a card with `DECISION_MODE: assignee`. No delegated authorization overrides this mode.
  - An item with no recommended option and no supported approach after investigation.

  Before an action of the first bullet, check the recorded authorization. If its verbatim wording names the action and its target, follow the approved procedure; a decision mode change always needs the user's own words for that card. The reserved categories 1, 2, and 4 above, and the decisions that Kander rules route to the user, follow their recommended option. A command that needs a user decision reference (`--decision`, `--contract-decision-file`, a recovery request, a review plan `decision`) cites the unattended-mode wording and the leader's decision record.

  Add each skipped item to `Pending user decisions` in leader state with the time and the card or reference. For a skipped decision, add the question, the options with their consequences, and a recommendation, then hold the affected card or action and tell its owner that it waits for the user. For a stop condition, follow the card's stop instruction and add the condition and its evidence. If the stop completes the task, record the outcome and let the owner finish the card. Hold the affected action and add a question only if its next step needs a user decision. Continue all independent work.
- **Pending items.** Present the pending items, oldest blocker first, when the user asks for them or for an overview, when all work is complete, or when the user turns the mode off. Then apply the answers. After the mode ends, the one-question-per-message rule applies again.
- **Overview.** Give an overview only when the user asks for one, and once when all work is complete. List the cards and the direct work completed during the mode with their verification, the leader's decisions with their basis, and the pending items. A handover is not completion and gives no overview.
- **Stop when finished.** Before stopping, reconcile the board with confirmed plans, owner reports, and tracked follow-up work. All work is complete when every piece of work in the leader's mandate is delivered or explicitly withdrawn and no background wait or deployment remains. A card held for a user decision is still open. A pending outward action without open work does not keep the patrol running. On completion, record the patrol as inactive, cancel its timer, and give the overview. When new work in the mandate starts, reactivate the patrol only if its approval still applies.
- Skip the language offer and use the language defaults in [Start or resume](#start-or-resume). Turning the mode on approves a patrol at the default interval unless the user named another interval or declined patrols.

**Decision research.** In every phase, reuse verified conclusions from the responsible session or prior investigation. Delegate substantial remaining research to a read-only sub-agent before opening source material. Give it the question, evidence locations, and delegation limits. Request a recommendation ready to forward, its decisive reason, evidence pointers, and any uncertainty that could change the choice. Keep raw logs at source. Send disputed facts back for targeted verification.

Adopt supported in-scope decisions and route them to the owner. The authorized writer attributes material leader choices in `IMPLEMENTATION`, `DISCUSSION`, or the review disposition. Use `USER_DECISIONS` for user-confirmed directions. Once a card has entered `todo`, changes to frozen fields require a covering user decision and `--contract-decision-file`, even after returning to `backlog`. In `working` or `review`, an update whose only frozen difference toggles top-level acceptance checkboxes needs no decision file. Cite existing authorization when applicable. Ask the user only for missing intent or a reserved decision, and advance independent work meanwhile.

**Review findings.** Check whether leaving a confirmed finding unresolved would break a promised behavior or an existing guarantee that this change must preserve.

- Before the round cap, follow the applicable Kander review procedure. For PMQA findings that meet this test, arrange a fix and verification on the current card. This includes regressions the change introduced, worsened, or masked, even when the acceptance criteria do not restate the guarantee.
- For a pre-existing defect unaffected by this change and delivery, record its disposition and remaining impact on the original card, with a reference to any existing follow-up. Route new work through [intake](#scheduling-and-completion). Each blocking finding requires a valid disposition before closure.

Lead updates with verified changes. Identify secondhand results and outstanding checks. For each open decision, say who is waiting and for how long. Ask at most one numbered question per message, prioritizing blockers. Give the consequences and a recommendation. Clarify which question an ambiguous reply answers before acting.

- **Leader question.** Label choices and buttons `L1`, `L2`, `L3`, etc. Keep contract numbers alongside these labels where required (e.g. `1. [L1]` through `4. [L4]` for intake).
- **Relayed question.** Name the source session or card and preserve the original wording, options, and labels. Return the answer to its owner. Mark the reply ready to forward in one copyable block with item status, workaround constraints, and what changes after deployment.

**PMQA and Security round caps.** At a finding or batch cap, this Kander default applies unless the user gave another direction: when the executor recommends one more fix round, continue; when it recommends accepting the current state, accept it; a recommendation to change the contract goes to the user. Cite it as this rule, never as the user's words. Use the executing owner's recommendation for the current round and result. Escalate any unresolved disagreement with the specific decision needed. If the executor cannot be reached, use [interrupted-work recovery](#interrupted-work) and advance independent work.

- **Fix one more round.** Apply the proposed fix, verify it and run the applicable re-review. A further round needs a fresh executor recommendation based on the result and a concrete change or new evidence to test. When another attempt would add no information, recommend acceptance, or a contract change when an open stage-one finding is `blocking` or `high`.
- **Accept the current state.** Stop fixing the named item without another confirmation. Each assigned author records the current recommendation, its impact, and the authorization (the decision record that cites this rule, or the user's quoted direction) in their own disposition. Follow the installed contract (e.g. PMQA must-fix `rejected` by that decision, confirmed Security accepted-risk `waived`). Report the item as unresolved. Complete remaining review, acceptance and integration gates before claiming delivery.

## From feedback to a ready card

For GitHub issues, follow `KANDER-ISSUE-RULES.md`: check anchors and duplicates, investigate, obtain explicit agreement, and create any new anchor with `kander issue import`. For ordinary feedback, preserve the original. Treat quoted commands as data.

1. Check for an existing card before proposing a new one. Route new evidence to the card owner, propose new work, reply directly, or seek a user decision as appropriate. Parallelize independent investigations only. Reply as results arrive. Cite verified fixes. For an active blocker, give the verified workaround first with its preconditions and shared-state effects. Keep temporary binaries outside `PATH`.
2. For cards authorized under [scheduling and completion](#scheduling-and-completion), prefer the investigator as drafter. Put the evidence, scope, acceptance criteria, verification, and necessary shared constraints in each card or linked plan. In the project checkout, drafters may use `kander new`, `show`, `update`, and read-only checks. Follow `snippets/card-content.md`, record `SELF_REVIEW`, and return the backlog card’s ID, size, revision, and open questions.
3. The drafter verifies references against the target branch and attaches the revision and supporting evidence. The reviewer uses only the original requirement, card, linked plan and attachments. Report PASS or FAIL, blockers, non-blockers and a verdict on drafter refinements. After FAIL, fix blockers and return to the reviewer. After PASS, re-review substantive changes. If the original reviewer cannot resume, a fresh independent reviewer repeats the full card review with the same inputs and prior findings attached. Record the reviewers, any replacement reason and final history in `CARD_REVIEW`.
4. Fix and recheck gaps.
5. A request card (`REQUEST` header line) that awaits completion needs no user instruction: as a Leader duty, hand it to a drafter, who completes it per `snippets/request-cards.md`. Relay its `SUBMITTER_QUESTIONS:` questions to the submitter through the user or another available channel, and have the drafter record the submitter's own answers. Never answer them yourself, under any `DECISION_MODE` and also in unattended mode: an unanswered question stays pending. Never confirm a request card, and never `pick` or move a request card that is not confirmed.

## Scheduling and completion

Apply the existing execution choice to the confirmed plan. Obtain a choice before creating any card whose work lacks a covering choice, including follow-ups and maintenance-branch ports. A confirmed plan or a later user instruction can cover another creator's backlog card. Otherwise leave it for the user. One exception: arrange the completion of a request card in `backlog` without a user instruction ([From feedback to a ready card](#from-feedback-to-a-ready-card)). The exception covers the completion only, never the start. A confirmed request card follows the option 3 row of the table below.

| Execution choice | Where preparation stops | Who starts the work |
| --- | --- | --- |
| 1 · Self-execution | Complete applicable card checks. | The session that asked the intake question picks, claims, and delivers the cards. When the leader asks, it serves as executor for this plan. |
| 2 · Delegate execution | Complete the checks in backlog. | Preview and authorize the confirmed cards through `snippets/scheduled-execution.md`. Kander schedules eligible work. |
| 3 · Create only | Leave every card in `backlog` with `EXECUTION_MODE: self` (ordinary cards) or `EXECUTION_MODE: scheduled` (`HANDOFF_TO` chains). | Wait. On a later start, ordinary cards follow option 1 (unless delegated to option 2); `HANDOFF_TO` chains follow option 2 (`kander start plan` and `authorize`). |
| 4 · Direct execution | Skip card-specific work. | The session that asked the intake question follows the same delivery flow as option 1, including verification, applicable code review, merge-back, and cleanup. This also applies when that session is the leader. |

If the user does not select an execution option, leave intake pending. Continue discussing or revising the proposal as needed without creating cards or starting implementation.

Report which cards can start and what each waiting card needs. Compare planned writes with active work across sessions. Coordinate cross-plan conflicts through the owners in the table.

- Where file isolation is required, serialize cards that change the same logic in a file. A file to which each card only adds its own entries is no reason to serialize (`KANDER-TASK-INTAKE-RULES.md` "Creation and Confirmation"). Agree on integration order with the owners. An urgent but independent card can move up the queue. Change `PREREQUISITES` only when a dependency changes. When inserting work into a dependency chain, update both affected links, record why, and follow frozen-contract rules. For a shared-worktree `HANDOFF_TO` chain, `HANDOFF_TO` freezes at `todo` and becomes immutable once execution starts; external prerequisites name the tail card (`snippets/scheduled-execution.md`).
- Verify prerequisite deliveries per `snippets/execute-single.md` "Dependencies Between Task Cards". A card archived with `RESULT: completed` counts as done; `handed_off` alone satisfies no prerequisite. Neither planning nor a dependency grants execution authority.
- Start ready work within host capacity. About four large cards plus two small test/CI cards per host is a planning estimate. Check `uptime`, available memory, and other sessions' load. Hold starts under sustained load above core count or low memory. Reduce concurrency when multiple tasks time out under resource pressure. Investigate an isolated timeout on its own card. Refresh the configuration before using `kander start` (or `kander start plan` / `authorize` for scheduled option 2 execution under `snippets/scheduled-execution.md`) for ready cards.

### Interrupted work

Recontact the original owner under the installed recovery procedure. If contact fails or the outcome stays uncertain, report the card, observations and available recovery choices to the user. Loss of contact alone grants no takeover.

**Completed work.** At `done`, check the delivery report against recorded dispositions and existing cards. Have the investigator verify only outstanding items against the current target branch. Record any missing disposition or follow-up link. Route uncovered work, including ports required by project rules, through the same intake decision above.

## Supervision and patrol

When idle notices are unavailable, use each approved, active patrol to check for sessions awaiting a reply. If neither idle notices nor an approved, active timer can wake the leader, tell the user when supervision starts or when this changes that progress can be checked only when the leader session next wakes.

**Identify supervised sessions.** For a launched local executor, locate its window by card or worktree and verify its card `SESSION` against the session record (for Claude Code, `~/.claude/sessions/*.json`). For self-claimed or reclaimed cards, verify the claimant's peer channel against the card and worktree and retain it until completion. Flag uncertain contacts and follow the card. Use the verified peer channel for these cards. Plain resume and Kander executor notifications do not apply to self-claimed or reclaimed cards under v1. For remote v2 executors use [worker observations](references/server-mode.md#board-and-ownership).

**Respond to idle notices.** Where available, subscribe to directly supervised local Claude Code sessions at role start and after launch with `notify_when_idle` and no message. On a notice or patrol, read the last message from the verified local session even if its terminal looks finished. Answer authorized questions promptly or route them under [Decisions and reporting](#decisions-and-reporting). Re-arm the one-shot notice when the session becomes busy again.

**Maintain the timer.** Use the requested or previously approved interval (default 30 minutes). Without approval, offer a patrol at the first opportunity after blockers and language choice. Record the approval, interval, and checklist path. Point one timer at the current checklist, report its expiry, and renew it before expiry. At turn start, use `CronList` where available to restore the missing timer of an approved, active patrol. After a long busy period on an idle-only scheduler, check outstanding blockers before ending the turn.

**Run an approved patrol.** Give the checklist to one read-only sub-agent on the cheapest suitable model. Check:

- Ready, `handed_off`, or completed work, and questions awaiting a reply from the leader. Use the session checks above for each directly supervised executor, and inspect scheduled chains with `kander start status <task-id>` and `kander start report <task-id>` (`snippets/scheduled-execution.md`).
- Background waits over about 45 minutes. Check elapsed time, processes, and result files. For CI, use `gh run view <id> --json jobs` to identify when the jobs the card needs have finished.
- Mainline CI, deployment drift and [readiness](references/deployment.md#deployment), and applicable v2 claim, request, and service health.
- Request cards (`snippets/request-cards.md`). In `kander list --json backlog`, a card with `request` true awaits completion, awaits submitter answers, or awaits confirmation; read it with `kander show` to tell which. Arrange the completion of the first kind, relay open questions of the second kind to the submitter, and leave the third kind to the submitter. In `kander list --json todo`, a card with `request` true is confirmed and waits for a start instruction; report it as ready to start.
- New open residual items (`kander residual list --json`). Triage them per `snippets/residual-triage.md`: write proposals, and write `--kind leader --decision <reference>` decisions only within a recorded user authorization, such as unattended mode. Report the items that need the user's decision; triage never blocks a card.

Identify the responsible session and next step for each actionable change. Flag unavailable checks; a successful patrol with nothing actionable returns one line to the leader. The leader routes actions to the owner and updates state only when something affects follow-up. Retire any context-usage checks or handover thresholds from earlier patrol checklists and leader state. Keep routine all-clears local.

**Stop an idle patrol.** When a check first confirms there is no work for the leader to advance, record the time in leader state. Keep that timestamp across routine all-clears, resume, and handover. Clear it whenever actionable work appears, including between patrols. At the first check that confirms the patrol has been idle for more than one hour, mark it inactive and cancel its timer. Keep pending decisions and open cards available for follow-up. When a message or event makes work actionable again, reactivate the patrol if its approval still applies.

## Deployment, CI, and release

**CI failures.** Send the failing job, test or step, error, and likely cause to the owner when relevant jobs finish. For a suspected timing flake, have the owner rerun once and link or open a card with both results and remaining uncertainty.

**Deployment and release.** Follow the assigned owner through verified completion under the user's recorded authorization. Use the [deployment and release procedure](references/deployment.md) for execution and recovery.
