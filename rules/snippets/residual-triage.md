# Residual Triage

Read this file before a session triages the project's residual ledger (`snippets/commands/residual.md`): on the user's request, or when a Leader has the residual items graded.

## Who Writes What

- The executing agent records the unresolved items of its card and may add a `hint`; it never triages them.
- A triage session that is not a Leader writes only proposals: `kander residual triage --file <JSON> --proposal`. A proposal changes no effective state.
- The user decides: per record with `--kind human`, or for a batch with `kander residual triage --accept-proposed --kind human`, optionally narrowed by `--category` or `--task`.
- A Leader writes `--kind leader --decision <reference>` only within an authorization the user recorded, and cites it in the reference. One authorization is standing: a Leader closes the items that need no card after a [grading](#grading), and cites that section. Never present a Leader decision as the user's.
- Triage never blocks a card: it runs later, in batches, or not at all.

## Steps

1. Read the open items: `kander residual list --json` (add `--include-deferred` to see `review-deferred` items).
2. Check each item read-only, and record the fact that decides it:
   - Covered: a card on the board already handles it (`kander list`, the card's goal and acceptance criteria). Propose `covered` with that card's ID.
   - Environment only: it waits for an environment, a device, or a manual check that no code change provides. Propose `batched` with a label that groups such items, for example `device-verification`.
   - Still valid: it still holds at the current `origin/<integration target>` (the local target ref on the local path); check the code or run a read-only check. When it needs its own work, propose `carded` only after the user created the card; until then leave it `open` and say so.
   - Duplicate: it has the root cause of another item. Propose `duplicate` with that item's ID.
   - Not worth doing: propose `no-action` with the reason.
3. Write one proposal per item with `evidence` (path:line, command and result, or card ID). Use the item's own words for unclear facts; mark an unchecked fact as unconfirmed.
4. Report to the user: the count per proposed state, the items that need a decision now, and the command that accepts the batch.

## Grading

A Leader's sub-agent does this check for `leader/leader.md` "Grade residual items". It reads the ledger, writes proposals, and never writes a decision.

1. Read the open items. When the latest proposal of an item already carries a grade, and neither the item nor the card or code it cites changed since, keep that grade.
2. Check every other item under "Steps", step 2.
3. Grade each item by its effect if it stays as it is, not by its category:

   | Grade | Effect |
   | --- | --- |
   | P0 | Breaks a promised behavior, loses or exposes data, or blocks delivery or release, with no acceptable workaround |
   | P1 | A confirmed defect or missing guarantee that users meet in ordinary use, or whose workaround is costly |
   | P2 | Limited effect: a rare condition, a cheap workaround, or a missing check of behavior that is in use |
   | P3 | Cosmetic or optional, or a recorded trade-off with no further effect |

   When a fact could not be checked, grade by the likely effect and write `unconfirmed`.
4. Decide whether the item needs a card. It does when it still holds, no card covers it, a change in the repository can resolve it, and the effect justifies the work. A P0 or P1 item that meets the first three conditions always needs one. Never close a P0 or P1 item whose validity is unconfirmed: leave it `open` and say what is missing.
5. Write one proposal per checked item. Start `reason` with the grade, for example `P2: <reason>`. An item that needs a card gets the state `open` and the reason `P1, needs a card: <reason>`. Submit them with `kander residual triage --file <JSON> --proposal`.
6. Write the decision file: the records of all items whose proposed state is `covered`, `batched`, `no-action`, or `duplicate`, with the same content, those that kept an earlier grade included. Do not submit it.
7. Return the list for the user, grouped from P0 to P3, with `None` for an empty grade. Give each item one line: its ID, the problem and its effect in plain words, and either that it needs a card or the state that closes it with the reason. Name the items that one card would cover together. Add the count per grade and the path of the decision file.
