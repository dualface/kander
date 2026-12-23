# kander update

## Purpose and users

Publishes a card document (the body `spec.md`, `plan.md`, `report.md`, or an ordinary attachment) under compare-and-swap. The only way an agent edits a card; direct file writes are forbidden.

## Syntax

```text
kander update <task-id> --document <relative-path> --file <UTF8-input> --expect-revision <revision> [--contract-decision-file <UTF8-decision>]
```

## Arguments

- `task-id`: the card.
- `--document <relative-path>`: `spec.md` for the body, or another canonical relative path without traversal.
- `--file <UTF8-input>`: the replacement content, prepared in a separate UTF-8 file or `-` to read from standard input (at most 4 MiB).
- `--expect-revision <revision>`: the revision that the last write command returned, or the one from `kander show --brief`.
- `--contract-decision-file <UTF8-decision>`: a user-authorized contract change after `todo/` (file path or `-` to read from standard input, at most 1 MiB; at most one input option may be `-`); Kander records the decision and the old and new frozen fields in `CONTRACT_DECISIONS`.

## Examples

```text
# Publish a new body of a card
kander update 20261118-example-task --document spec.md --file /tmp/spec.md --expect-revision 3
```

## Preconditions

- Obtain the revision from the last write command or `kander show --brief <task-id>` first; prepare the replacement in a separate file.
- After `todo/`, the frozen fields (`GOAL`, `USER_DECISIONS`, `EXPECTED_OUTCOME`, `ACCEPTANCE_CRITERIA`, `OUT_OF_SCOPE`, `SIZE`, `DIFFICULTY`, `RISK`, `SCALE`, `INTEGRATION_TARGET`, `HANDOFF_TO`) change only with `--contract-decision-file`. Once a handoff chain freezes on start, `HANDOFF_TO`, `INTEGRATION_TARGET`, frozen contract fields, and `THREAT_MODEL` become immutable for that chain (`board.handoff_frozen_edge_immutable`), and `HANDOFF_TO` cannot be edited outside `backlog/` or `todo/`. For `DIFFICULTY`, `RISK`, and `SCALE`, a contract decision may only raise a field; lowering is refused (`snippets/card-assessment.md`). One exception: in `working/` or `review/`, an update whose only frozen difference toggles line-start markers of top-level acceptance items between `- [ ] ` and `- [x] ` needs no decision file and records no `CONTRACT_DECISIONS` entry.
- A card that still belongs to a retired task group accepts only a `spec.md` update that removes `TASK_GROUP`, `DISPATCH_ID`, and `EXECUTION_EPOCH` (existing group `PREREQUISITES` may be kept or removed, never added); afterwards it is an ordinary card. See `snippets/legacy-group-conversion.md` for per-state commands and dependency rewrite order.
- Never writes managed `reviews/`, `decisions/`, manifests, indexes, or control records; dedicated producers own them.
- A contract change on a card that has a review plan needs a new batch in the same, still unsealed plan (`snippets/review-run.md` "Carrying Conclusions Forward"). A sealed plan takes no new batch: before deciding such a change, check `sealed` in `reviews/plan.json` (`kander show <task-id> --document reviews/plan.json`), and when it is sealed, leave this card's contract unchanged and carry the new requirement in a new card with its own plan.

## Effects

- When a card carries the assessment lines and `DIFFICULTY` and `SCALE` decide the derived `SIZE`, Kander writes the derived `SIZE` on `spec.md` updates (`snippets/card-assessment.md`).
- Full-body replacements preserve `LANGUAGE`, `SUBMITTER`, `REQUEST`, `ASSIGNEE`, `DECISION_MODE`, `OWNER`, `SESSION`, `WINDOW`, the timestamps, `RESULT`, execution metadata, and managed sections (`REVIEWS`, `DECISIONS`, `*_RESOLVED`, `CONTRACT_DECISIONS`, `CONFIRMATIONS`, `LIFECYCLE_DECISION`).
- A request card's `request.md` is managed and cannot be written through `update`, even with a contract decision. On an ordinary card, `request.md` remains an ordinary attachment.
- Legacy file cards are read-only: the command fails before side effects and directs the caller to offline `kander server maintain --project NAME`.

## Output

- The new revision. With `--json`: `task_id`, `document`, and `revision`.

## Rejections

- A revision conflict: read and reconcile the current document before retrying.
- A repeated `INTEGRATION_TARGET` line, or a value that is not a valid branch name (`snippets/git-integrate.md` "Integration Target").
- An invalid `HANDOFF_TO` header (repeated line, non-existent or self target, multiple comma-separated targets, fan-in from another card, cycle with `PREREQUISITES`, mismatched `INTEGRATION_TARGET` across the chain, legacy group card participation, or modifying `HANDOFF_TO` / frozen chain contract fields outside allowed states).
- Invalid assessment lines (only some of the three lines, a duplicate line, an unknown value, or removing an existing assessment line), an explicit `SIZE` that disagrees with the derived `SIZE`, or lowering `DIFFICULTY`, `RISK`, or `SCALE` after `todo/` (also with a contract decision).
- A frozen-field change without a decision file, a managed path, a non-canonical path, an archived card, or a bound card without the grant.
- A rejected managed field or section, managed path, duplicate field or section, or frozen-contract change adds a localized next step on the following line: keep the line or section exactly as `kander show` prints it and use the command that writes it, merge duplicates into one place, or write execution records into `DISCUSSION` or `IMPLEMENTATION`. Follow that step instead of retrying the same content.
- A missing task ID, an option without a value, passing `-` to both `--file` and `--contract-decision-file`, or an unknown option is a usage error.
