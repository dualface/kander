# kander check

## Purpose and users

Validates cards and probes executing agents (`check`), and analyzes a Git delivery (`check delivery`) or the overlap between two branches (`check overlap`).

## Syntax

```text
kander check [--all] [task-id ...]
kander check delivery --base <ref> [--commit <ref>]
kander check overlap --source <ref> [--head <ref>]
```

## Arguments

- `check [--all] [task-id ...]`: validate the board or the named cards; `--all` includes `done/` and `archived/`.
- `check delivery --base <ref> [--commit <ref>]`: `git diff --check` of `base..commit`, plus the files that the range adds with more than 1000 lines or grows past 1000 lines. `--base` is a commit or ref that must be an ancestor of `--commit`; `--commit` defaults to `HEAD`.
- `check overlap --source <ref> [--head <ref>]`: paths changed on both sides of the merge base; `--head` defaults to `HEAD`.

## Examples

```text
# Check the whole board
kander check

# Check one card
kander check 20261118-example-task

# Check a delivery against its base and print JSON
kander check delivery --base origin/develop --json

# Find the paths changed on both sides of a branch
kander check overlap --source origin/develop --json
```

## Preconditions

- `check` needs a checkout bound to a service project (`kander init`) and a reachable service. `delivery` and `overlap` are board-free and run in any Git worktree; `delivery` rejects a non-ancestor base.

## Effects

- `check` by default checks invalid entries outside `done/` and `archived/` and exits non-zero on errors; `--all` includes those two columns. For `todo/`, `working/`, `review/` cards it also checks contract completeness with the `todo/` gate rule: a missing or empty `GOAL`, `EXPECTED_OUTCOME`, `ACCEPTANCE_CRITERIA`, or `OUT_OF_SCOPE`, a leftover `<FILL_IN>` placeholder in those sections, or acceptance criteria without `- [ ]` items is invalid. With task IDs, only the targets and cross-state or cross-form conflicts are checked, including targets in `done/` or `archived/`.
- For reviews it validates intents, manifests, indexes, original hashes, language, membership, and predecessor relations; it infers no semantic PASS and closes no batch.
- A repeated `INTEGRATION_TARGET` line or an invalid value fails validation on every selected card.
- In all modes it parses `PREREQUISITES` of applicable cards and confirms references exist and dependencies are acyclic; targeted checks traverse reachable dependencies. Prerequisites in `done/` or `archived/` are only confirmed to exist unless `--all`. Unsatisfied dependencies do not fail `check`.
- `check` also reports missing or conflicting review intents, incomplete publication, index/manifest/hash mismatches, language or member conflicts, and broken predecessor chains; it never infers PASS from prose and closes no batch.
- A review plan target that differs from its batch target is a warning when the checked card and every card of the batch are in `done/`, `archived/`, or `trash/`; otherwise it is an error. Warnings are listed in full and never change the exit code. Every other problem is an error.
- No arguments and `--all` probe all `working/` cards; targeted checks probe only the specified `working/` cards, never `review/`. Before the summary line, a liveness section is printed, with a reason for each card. `alive`: agent and available session identity match, or a foreground or console process identity matches completely; presence only, not readiness or progress. `alive-orphaned`: the agent of a `foreground` card runs, but the Kander process that started it is gone. `stopped`: pane gone or mismatched and a valid reverse lookup found nothing, or the recorded process exited, its ID was reused, or the system restarted. `drifted`: uniquely reverse looked up to a new pane, attached as the new address. `identity-mismatch`: a process holds the recorded ID and start time but runs another executable, or the card moved to another execution; never treat it as alive. `unprobeable`: the platform has no process identity, or it refused the probe. `unknown`: invalid session/window, a foreground or console card without a process identity, probe failure, lookup error, timeout, or multiple matches; it does not prove the session stopped. `unprobeable` and `unknown` never read as alive. Next steps: for `alive-orphaned`, adoption or a takeover; for `stopped`, a takeover; for `identity-mismatch`, `unprobeable`, and `unknown`, verify by hand. Probe errors count as `unknown` (a refused probe as `unprobeable`), write no card, and do not affect the exit code. Probes share a bounded per-card and batch budget; unfinished cards keep an `unknown` reason.
- `kander check delivery` and `kander check overlap` are board-free, read-only Git analyzers. They do not locate a kanban directory, do not fetch or write refs, and invoke Git through a process argv with no shell. `delivery` defaults `--commit` to `HEAD`, requires `--base`, rejects a non-ancestor base, and reports `git diff --check` plus physical line-count candidates. `overlap` defaults `--head` to `HEAD`, requires `--source`, and reports the path intersection of both sides of the merge base, including rename and copy old and new paths. Never substitute `comm`, `git diff --name-only` pipelines, or other shell pipelines for these commands.

## Distributed project

In a distributed project, the ordinary check runs structural and review-evidence validation on the server, then displays generation-bound worker observations. It does not scan a local board or probe another host's terminal address. Delivery and overlap remain local, board-free Git checks.

## Output

For supervised writers use the displayed handoff and schedule facts (JSON `flows`) for recovery. A terminal probe cannot prove that every descendant has exited.

- `check`: diagnostics per card, the liveness section, and a summary line. With `--json`: `exit_code` (integer, the exit status), `output` (string, the structural report), and `liveness` (array, one entry per `working` card: `task_id`, `agent`, `status`, `channel`, `container`, `detail`, `new_window`, `observed_at`, `runtime_state`, `observation_valid`). Errors are `notices` with the code `check_diagnostic` and warnings are `notices` with the code `check_warning`; `output` states the number of warnings when there are any. The exit status is 1 with at least one error and 0 without. The exit status is the exit status of the analysis, not a failure.
- `delivery` and `overlap`: human-readable lines, a convenience; the JSON is the machine-readable contract. With `--json`, one schema-versioned object with `"error": null` when completed (`delivery` uses `status` `pass`, `fail`, or `review-required` and lists `diff_check`, `added_over_limit`, `crossed_limit`; `overlap` uses `status` `pass` or `action-required` and lists `paths`). A check that could not finish (an argument, Git, output-limit, or internal error) is the error object, with a `check_` code: `check_invalid_ref`, `check_not_ancestor`, `check_not_repository`, `check_git_unavailable`, `check_no_merge_base`, `check_output_limit`, `check_parse`, or `check_internal`.
- Exit codes of `delivery` and `overlap`: 0 is a completed check with no action, 1 is a completed check with findings, 2 is a usage error, and 3 is an incomplete Git or execution error. Never record PASS after an incomplete check.

## Rejections

- An unknown option, a duplicate flag, a missing `--base` or `--source`, or an unexpected argument is a usage error (exit 2 for `delivery` and `overlap`).
