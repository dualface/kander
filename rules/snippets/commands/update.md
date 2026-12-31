# kander update

## Purpose and users

Upgrade Kander without a project, or publish a card document by revision.

Without a task ID, upgrade the installed Homebrew formula or verified direct binary, open Microsoft Store updates, or show the WinGet command. When the binary is already up to date (`up_to_date`), managed by WinGet (`manual`), or opened in Microsoft Store on an eligible install, also check GitHub Releases for the latest applicable rules package, verify its `digest`, and install or repair it when `install.SupportsOnlineRulesUpdate()` allows online rules updates.

Agents edit cards only with the task-ID form. Never write card files directly.

## Syntax

```text
kander update
kander update <task-id> --document <relative-path> --file <UTF8-input> --expect-revision <revision> [--contract-decision-file <UTF8-decision>]
```

## Arguments

- `task-id`: the card. Required with any card flag.
- `--document <relative-path>`: canonical path without traversal, e.g. `spec.md` (body), `plan.md`, `report.md`, or an attachment.
- `--file <UTF8-input>`: replacement file (4 MiB maximum).
- `--expect-revision <revision>`: revision from the last write or `kander show --brief`.
- `--contract-decision-file <UTF8-decision>`: user authorization after `todo/` (1 MiB maximum). Kander records it and both frozen field sets in `CONTRACT_DECISIONS`. Use `-` for stdin on at most one input.

## Examples

```text
# Upgrade Kander outside a project
kander update

# Publish a new body of a card
kander update 20261118-example-task --document spec.md --file /tmp/spec.md --expect-revision 3
```

## Preconditions

- Run an installed release to upgrade.
- After `todo/`, changing `GOAL`, `USER_DECISIONS`, `EXPECTED_OUTCOME`, `ACCEPTANCE_CRITERIA`, `OUT_OF_SCOPE`, `SIZE`, `DIFFICULTY`, `RISK`, `SCALE`, `INTEGRATION_TARGET`, or `HANDOFF_TO` requires `--contract-decision-file`. Assessments can only rise (`snippets/card-assessment.md`). In `working/` or `review/`, toggling only top-level acceptance markers (`- [ ] ` / `- [x] `) needs no decision or record. Edit `HANDOFF_TO` only in `backlog/` or `todo/`. Starting a handoff chain freezes these fields and `THREAT_MODEL` for the chain (`board.handoff_frozen_edge_immutable`).
- For retired task groups, only convert `spec.md` to an ordinary card by removing `TASK_GROUP`, `DISPATCH_ID`, and `EXECUTION_EPOCH`. Keep or remove existing group `PREREQUISITES`, never add them. Follow `snippets/legacy-group-conversion.md`.
- Dedicated commands own managed `reviews/`, `decisions/`, manifests, indexes and control records.
- Before changing a contract, check `sealed` with `kander show <task-id> --document reviews/plan.json` if a review plan exists. Add a batch to the same open plan (`snippets/review-run.md` "Carrying Conclusions Forward"). If sealed, leave the contract unchanged and create a new card with its own plan.

## Effects

- After an upgrade run `kander` to finish setup.
- When a card carries the assessment lines and `DIFFICULTY` and `SCALE` decide the derived `SIZE`, Kander writes the derived `SIZE` on `spec.md` updates (`snippets/card-assessment.md`).
- Full-body replacements preserve `LANGUAGE`, `SUBMITTER`, `REQUEST`, `ASSIGNEE`, `DECISION_MODE`, `OWNER`, `SESSION`, `WINDOW`, the timestamps, `RESULT`, execution metadata, and managed sections (`REVIEWS`, `DECISIONS`, `*_RESOLVED`, `CONTRACT_DECISIONS`, `CONFIRMATIONS`, `LIFECYCLE_DECISION`).
- A request card's `request.md` is managed and cannot be written through `update`, even with a contract decision. On an ordinary card, `request.md` remains an ordinary attachment.
- Legacy file cards are read-only: the command fails before side effects and directs the caller to offline `kander server maintain --project NAME`.

## Output

- Without a task ID, the installation method and outcome, followed by the rules package outcome when checked. With `--json`, `method` (homebrew, store, winget, direct), `current`, `message`, and `status` (`updated`, `up_to_date`, `store_opened`, or `manual`). The last two require user action. `target` gives the resulting version for Homebrew and direct installs. `formula` identifies the Homebrew formula. `command` gives the WinGet command. When rules packages were checked, `rules` holds `status` (`updated`, `up_to_date`, or `failed`), `previous`, `current`, `changed_files`, optional `backed_up`, and `message`. With `--json`, when `rules.status` is `failed`, the command writes this result object to standard output, leaves standard error empty, and exits with status 1.
- With a task ID, the new revision. With `--json`: `task_id`, `document`, and `revision`.

## Rejections

- An upgrade failure returns `update_failed`, except that with `--json` a rules package failure (`rules.status` is `failed`) writes the result object to standard output with empty standard error and exits 1. A card flag without a task ID is a usage error and cannot start an upgrade.
- A revision conflict: read and reconcile the current document before retrying.
- A repeated `INTEGRATION_TARGET` line, or a value that is not a valid branch name (`snippets/git-integrate.md` "Integration Target").
- An invalid `HANDOFF_TO` header (repeated line, non-existent or self target, multiple comma-separated targets, fan-in from another card, cycle with `PREREQUISITES`, mismatched `INTEGRATION_TARGET` across the chain, legacy group card participation, or modifying `HANDOFF_TO` / frozen chain contract fields outside allowed states).
- Invalid assessment lines (only some of the three lines, a duplicate line, an unknown value, or removing an existing assessment line), an explicit `SIZE` that disagrees with the derived `SIZE`, or lowering `DIFFICULTY`, `RISK`, or `SCALE` after `todo/` (also with a contract decision).
- A frozen-field change without a decision file, a managed path, a non-canonical path, an archived card, or a bound card without the grant.
- A rejected managed field or section, managed path, duplicate field or section, or frozen-contract change adds a localized next step on the following line: keep the line or section exactly as `kander show` prints it and use the command that writes it, merge duplicates into one place, or write execution records into `DISCUSSION` or `IMPLEMENTATION`. Follow that step instead of retrying the same content.
- An option without a value, passing `-` to both `--file` and `--contract-decision-file`, or an unknown option is a usage error.
