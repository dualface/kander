# kander next

## Purpose and users

Prints the single next step, exact command lines, and any on-demand rule section for a card. Used by executing agents on standalone cards and supervised shared-checkout chains.

## Syntax

```text
kander next [--read] <task-id>
```

## Arguments

- `<task-id>`: the card to inspect.
- `--read`: also print the text of the rule section that the step names. The step, the commands, and the section named are the same as without it.

## Examples

```text
# Print the next step for a card
kander next 20261118-example-task

# Print the next step with the text of its rule section
kander next --read 20261118-example-task
```

## Preconditions

- Bound to a service project (`kander init`) with a reachable service holding the card in any state.
- Uses only existing read-only `/api/v1` routes under protocol 17 and read-only local Git commands (no fetch, commit, or ref writes).

## Effects

- Read-only: sends no write requests to the service beyond opening the bound project session (without starting the credential worker), and runs no mutating Git commands.
- Inspects the card (`show`, `claim`, `delivery`), review progress and plan/batch state, task integration view, completion document (`SUMMARY` or `report.md`), and residual records to derive one deterministic next step.
- For a standalone card, covers `backlog`, `todo`, `working`, `review`, `done`, `archived`, and `trash`, recommending `kander review open`, `kander review dispose`, `kander review finish`, `kander review skip`, and `kander deliver` where applicable. In a project without a registered repository, directs manual Git integration via `snippets/git-integrate.md` without `kander deliver` or `move review`, checking target containment read-only against `origin/<target>` when `origin` exists or local `<target>` otherwise.
- The review commands of a standalone card take the short forms (`--card-context`, `--advance-reason`, `dispose`, `extend-plan --seal`), so that the only JSON to write is the `dispose` file. A supervised chain and a batch with several cards keep the JSON forms.
- For a standalone card in `working/` or `review/` without a standing claim, outputs `phase` `claim-missing` with read-only commands and `snippets/failure-recovery.md` "Failure Recovery".

## Output

A shared stage yields `handoff-stage`. A confirmed handoff waits for the tail. Scheduled and completed chains expose status, recovery or report commands. Follow `snippets/scheduled-execution.md` for the supervised path.

- Text mode prints `Task`, `State`, `Phase`, the English `step` guidance (at most 1500 bytes), `Commands` (when non-empty), and `Read: <file> "<section>"` (when that step needs a rule section). With `--read`, a blank line and the text of that section, heading included, follow the `Read:` line. The text comes from the installed rules root, or from the copy embedded in `kander` when the file is not there.
- With `--json`: one object with `task_id` (string), `state` (string), `phase` (string), `step` (English string, at most 1500 bytes), `commands` (string array, `[]` when empty), and optional `read` (`{"file": "...", "section": "..."}`, omitted when no rule file is needed for this step). With `--read`, `read_text` (string) carries the text of that section; it is absent when `read` is.

For an internal shared tail the implementation range begins at the head baseline. Delivery and completion point to the shared host. Preserve the shared checkout and refs for dismissal.

## Rejections

- Missing or extra positional arguments, or an unknown flag: usage error (exit 2) before contacting the service.
- Unbound checkout (`not_configured`), unreachable service (`unreachable`), server not ready (`not_ready`), authentication or authorization errors (`forbidden`), unknown card (`not_found`), invalid `INTEGRATION_TARGET`, or a failed read-only Git probe in an unregistered-repository project: exits 1 without writing state.
- `api.CodeNotFound` from `TaskIntegration` is treated as no integration record only when the project has no registered `Remote` (or as integration incomplete when `Remote` is set in `review/`); transport, `not_ready`, and authorization errors always fail.
