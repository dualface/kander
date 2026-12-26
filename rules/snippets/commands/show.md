# kander show

## Purpose and users

Prints one card, or with `--document` one document of it. Every agent that edits a card first obtains its current revision here (`KANDER-KANBAN-RULES.md` "Entries and Documents"). It is also the only way to read a card document other than `spec.md`.

## Syntax

```text
kander show [--brief | --section <NAME>... | --document <relative-path>] <task-id>
```

## Arguments

- `task-id`: the card.
- `--brief`: print the state, the revision, the claim, and the header fields, without the body.
- `--section <NAME>`: repeated; print only the level-2 sections (`## NAME`) of the card with these names, in the given order. `--brief`, `--section`, and `--document` exclude each other.
- `--document <relative-path>`: print a card document or a managed evidence file. The path follows the rules of `kander update --document`: relative and canonical, with no `.` or `..` segment, no backslash or colon, no segment that starts with `.` or ends with a space or a dot, and `spec.md` in lower case. Given at most once. An empty value is a path error, not a usage error.

## Examples

```text
# Print a card
kander show 20261118-example-task

# Print a card as JSON to read its revision
kander show --json 20261118-example-task

# Read the current revision without the body
kander show --brief 20261118-example-task

# Print two sections of a card
kander show --section GOAL --section DISCUSSION 20261118-example-task

# Print the plan document of a card
kander show --document plan.md 20261118-example-task
```

## Preconditions

- A checkout bound to a service project (`kander init`) and a reachable service; the project holds the card, in any state.
- A legacy file card has only `spec.md`; any other document reports as missing until offline `kander server maintain --project NAME` migrates the card.

## Effects

- Read-only. The server reads the card revision before the document, so a document that changes in between moves the revision and `kander update --expect-revision` rejects the stale one.
- Reads only documents stored with the card on the server.

## Output

Scheduled or shared cards expose `flow` with previous and next IDs, authorization and host, pending or completed outcome, cleanup state, reason and next action. A completed tail includes `handoff_report`. The spec document remains unchanged.

- `kander show` prints the current state and the service location (`kander-server:<project>/<task-id>`, not a file path) before the card body.
- With `--document`, `kander show` prints only the document text, byte for byte, without the state and location header. The text of `spec.md` equals the `text` of `kander show --json`.
- With `--json`: one object. Without `--document`: `task_id`, `state`, `revision` (the card revision `kander update --expect-revision` expects), `operation_id`, `text` (the body), `observed_at` (RFC 3339), and, when present, `claim` (the claim view), `move_receipt`, and `delivery`.
- `claim.branch_snapshot` records `branch_mode`, `policy_revision`, and `scope` at the first claim. A legacy record may omit it. The card's mainline branch comes from it (`main` for `main-only`, `develop` otherwise), not from `kander config --json` (`snippets/git-integrate.md` "Integration Target").
- `--brief` prints the state and location, `Revision: <n>`, the claim, and the header lines. With `--json`: the object of `kander show --json` without `text` and with `header` (map string to string): each header field name with its value.
- `--section` prints only the named sections with their headings. With `--json`: `task_id`, `state`, `revision` (integer), and `sections` (array of object: `name` and `text`, both string).
- With `--json` and `--document`: `path` (the requested relative path), `text`, `sha256` (the hex digest of `text`), and `expected_revision` (the card revision).

A shared task may also carry the chain outcome. A tail exposes its cumulative review base and size. A handed-off predecessor retains its state after the tail completes.

## Rejections

- A missing task ID, a task ID that is an option, more than one task ID, a `--document` without a value, or a repeated `--document` is a usage error; an unknown card is an error.
- `--brief`, `--section`, and `--document` together are a usage error. A section that the card does not have fails with `section_not_found`; the message lists the existing sections and nothing is printed.
- A path that is not canonical, or a hidden, absolute, or traversing path, is rejected by the server.
- A missing document fails with a not-found error that names the path. A document that is not valid UTF-8 fails; nothing is printed.
