# Residual Triage

Read this file before a session triages the project's residual ledger (`snippets/commands/residual.md`): on the user's request, or when a Leader patrols.

## Who Writes What

- The executing agent records the unresolved items of its card and may add a `hint`; it never triages them.
- A triage session that is not a Leader writes only proposals: `kander residual triage --file <JSON> --proposal`. A proposal changes no effective state.
- The user decides: per record with `--kind human`, or for a batch with `kander residual triage --accept-proposed --kind human`, optionally narrowed by `--category` or `--task`.
- A Leader writes `--kind leader --decision <reference>` only within an authorization the user recorded, and cites it in the reference. Never write a decision the user did not give.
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
