# Self-Review

Read this file when `KANDER-REVIEW-RULES.md` "Review Stages" resolves a role to `self`. The executing agent then reviews its own delivery for that role in its own session. It never runs `kander review` for that role and never delegates the role to another agent.

## When It Applies

- `self` decides who reviews, not whether a review is due. A role applies under the same conditions as with `auto`: `PMQA` whenever review is triggered, `Security` only on a Security trigger condition of `KANDER-REVIEW-RULES.md` "Review Profiles". A role that does not apply is N/A and needs no self-review.
- A role runs a reviewer instead when the user asks for an independent review or a higher source in "Review Stages" requires the role. Never replace a reviewer run with a self-review, also when the reviewer is unavailable.
- `review_mode` `combined` needs a reviewer for both roles. When one role is `self`, run the other role alone.

## Order

A self-review takes the place of the reviewer in the stage of its role: `PMQA` first, `Security` after `PMQA` has passed or has no open must-fix finding.

| `PMQA` | `Security` | Order |
| --- | --- | --- |
| self-review | self-review | `PMQA` self-review, `Security` self-review, `kander review skip` |
| self-review | N/A | `PMQA` self-review, `kander review skip` |
| N/A | self-review | `Security` self-review, `kander review skip` |
| self-review | reviewer | `PMQA` self-review, `kander review open`, `Security` runs, `kander review finish` |
| reviewer | self-review | `kander review open`, `PMQA` runs until it passes, `Security` self-review, `kander review finish` |

- In the last row, the plan names `Security` N/A before its self-review is done. Never run `kander review finish` before the self-review is complete.
- In the last row, a fix of the `Security` self-review does not reopen `PMQA`. Commit it, move the batch target to `HEAD` with `kander review advance` (`snippets/review-batches.md` "advance") and the reason `Security self-review fix`, then finish the batch. This is the one use of `review advance` for a fix that is not mechanical.

## Procedure

Do these steps for each `self` role when its turn comes.

1. Finish the implementation, run `KANDER-CODE-RULES.md` "Delivery Self-Check", and commit everything.
2. Read `KANDER-REVIEW-RULES.md` "Goals and Boundaries", the tier table in "Preconditions and Execution", and the "Review Profiles" entries that the change hits. They bind a self-review like a reviewer.
3. Read the complete diff from the review base (`snippets/review-run.md` "Review Base") to `HEAD` again. A supervised tail uses the frozen head baseline. Never conclude from the memory of writing the code.
4. Check the diff for the role:
   - `PMQA`: each acceptance criterion against the code path, text, or measurement that delivers it; then the callers of each changed behavior for logic errors, regressions, incomplete changes, and broken module boundaries; then whether the tests run the production path and assert its result, and whether a bug fix has a test that fails at the review base.
   - `Security`: each untrusted input across its trust boundary to where it takes effect; then authentication, authorization, credential, and isolation changes; then whether a realistic sequence of steps exploits them.
5. Give each finding a tier, the file and line, the trigger, the consequence, and a closing check: the scenario and the result that it must give when the finding is fixed. State explicitly when there is no finding.
6. Handle each finding:
   - `PMQA` `blocking`, `high`, or `medium`: fix and commit it, or reject it on the grounds of `snippets/fix-round.md` "Main Agent Verification Duty". An item that this section calls Unverifiable needs a user decision.
   - `Security` `blocking`, `high`, or `medium`: fix and commit it, reject it with evidence, or keep the risk and record the evidence, the impact, and the reason.
   - `low`, `recommend`, or `suggest`: no change is required. Keep it as an unresolved item.
7. After a fix, re-review it:
   - Run the closing check of each finding that the fix addresses, and search the whole review range for other locations with the same root cause. The finding stays open while its closing check fails or one of these locations is not fixed.
   - Repeat items 3 to 6 of the Delivery Self-Check and steps 3 to 6 above on the range from the last self-reviewed commit to `HEAD`.
8. The self-review of the role is complete when every finding of every round is fixed with a passing closing check, rejected, or kept as step 6 allows. The round cap of `KANDER-REVIEW-RULES.md` "Conclusions and Failure Handling" applies.

## Records

- Record one entry per role under `IMPLEMENTATION`, next to the Delivery Self-Check results; add the section when the card has none. Work without a card records it in the final report. The entry holds the role, the source of `self`, the full base and `HEAD` SHAs, what was checked, and each finding with its tier, its closing check, its disposition, and its fix commit with the result of the closing check, or its basis.
- Put each finding that stays open, each rejected must-fix finding, and each retained risk on the unresolved items list and into `kander residual record`. No review run exists, so the ledger takes nothing from a review snapshot.
- In the review plan the role is `N/A`, with this reason: `self-review by the executing agent; record in IMPLEMENTATION`. Kander does not check the record.
  - No role runs a reviewer: `kander review skip` (`snippets/review-not-applicable.md#Standalone Cards`). Its one `--reason` names each role: `PMQA self-review by the executing agent, record in IMPLEMENTATION; Security <reason and rule basis>`.
  - Another role runs a reviewer: `kander review open` with `--role <ROLE>="N/A: self-review by the executing agent; record in IMPLEMENTATION"` and the other role `required`.
- In the completion report write "self-review" for the role, with the number of findings by tier and the fixes. Never report a self-review as `PASS`, "review passed", or an independent review.
