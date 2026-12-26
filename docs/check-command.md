# Check command (`kander check`)

`kander check` has three forms. The no-mode form is the existing board structural validator plus, in the full binary, the liveness section. `delivery` and `overlap` are board-free, read-only Git analyzers. They do not locate `kanban/`, do not fetch, and do not write refs, the index, or the worktree.

```sh
kander check [--all] [task-id ...]
kander check delivery --base <ref> [--commit <ref>]
kander check overlap --source <ref> [--head <ref>]
```

Git is invoked with `exec.CommandContext` and a direct argv. There is no shell, and refs are resolved to commit IDs with `--end-of-options` before any diff. Paths are read from `git diff --name-status -z --find-copies-harder`. Every Git subprocess sets `GIT_OPTIONAL_LOCKS=0`, `GIT_TERMINAL_PROMPT=0`, `GIT_NO_LAZY_FETCH=1`, and a C locale so missing objects fail instead of fetching and so error text stays stable. Commit and path fields never include host-absolute paths or timestamps, and invalid-ref errors do not echo the supplied ref.

## Integration target and handoff graph problems

For every card the no-mode form selects (`backlog/`, `todo/`, `working/`, `handed_off/`, `review/`, and `trash/` by default; `done/` and `archived/` too when a card is named or `--all` is set) it checks the optional `INTEGRATION_TARGET` and `HANDOFF_TO` header lines (see [Directory cards](directory-cards.md#integration-target) and [Linear worktree handoff contract](handoff-contract.md)). Each of these is a problem and makes the exit code non-zero:

- `INTEGRATION_TARGET` appears more than once or is not a valid branch name;
- `HANDOFF_TO` is repeated, invalid, self-referential, cyclic (including with `PREREQUISITES`), convergent (multiple incoming edges), targets a missing or incompatible card, or disagrees with the chain's `INTEGRATION_TARGET`.

## Full-board review gate

The review gate checks all selected cards in one read-only `project.sqlite` WAL snapshot (`ReadTx`). It reads the review control group (`00000000-review-archive-group` in `group_documents`), the selected cards, and any cards named by retained historical multi-member plans from that single consistent snapshot, caching loaded review runs across cards and batches (new plans bind a single card or chain tail).

## Errors and warnings

A structural or review evidence problem is an error, with one exception. A review plan records a target commit for each batch, and the batch records its own. When the two differ, the check reports `plan target X != batch target Y for B`. The cards concerned are the checked card and every card in the `task_ids` of the batch:

- When all of them are in `done/`, `archived/` or `trash/`, the mismatch is a warning. Those cards cannot be corrected any more.
- When one of them is in `backlog/`, `todo/`, `working/`, `handed_off/` or `review/`, or is not on the board, the mismatch is an error.

Each checked card and mismatched batch gives one warning, which starts with the ID of the checked card. Every other problem of a finished card stays an error, so `kander check --all` still reports damaged evidence through its exit code. This differs from an import, which accepts any problem of finished cards as a warning (see [Distributed server](distributed-server.md)). The completion gate, `kander review progress` and `kander next` treat every target mismatch as an error.

A target mismatch does not end the check of a review run or of a card's review gate: a run's originals, card copies, predecessors, sidecar and findings are still verified, and the gate keeps checking the batch chain, dispositions, closure bindings and later batches of the plan using each batch's own target commit. A run that reviewed the plan target of such a batch counts as part of the batch. Each mismatched batch is graded by the rule above—a warning when the checked card and every card in the batch are terminal, and an error otherwise—and damage in dispositions, closures or later batches is reported as an error next to it; for problems other than target mismatches, the review gate still stops at its first error.

Warnings never change the exit code. The server returns them in the optional `warnings` field of the check result, and the structural report in `output` gets a line with their number. The client prints each one on stderr as `warning: ...`; with `--json` each one is a notice with the code `check_warning`, and errors keep the code `check_diagnostic`. An older client shows only the number.

Disposition records written before task groups were retired can hold an `authorization` object. The check reads them with that object, because closure copies and view digests cover it. It grants nothing, and new dispositions that carry it are refused.

## Liveness results

After structural validation, the default and `--all` forms read the service task summaries for worker observations and handoff flows. The summaries omit card bodies. If an embedding host forbids the list route, the client requests the original full snapshot under that route’s own authorization. Other list errors propagate. A check with task IDs reads a snapshot of those tasks only. Both paths use the server observation time and claim from the same response. They print results in task ID order and report liveness only for standalone `working/` cards. Shared handoff members have flow information instead. The client does not probe terminals during this check.

| Result | Meaning | Next step |
| --- | --- | --- |
| `alive` | Agent and session identity match, or a process identity matches completely. Presence only. | None. |
| `alive-orphaned` | The agent of a `foreground` card runs. The Kander process that started it is gone. | Adoption or a takeover. |
| `stopped` | Pane gone with no reverse lookup hit, or the process exited, its ID was reused, or the system restarted. | Takeover. |
| `drifted` | The session moved to a new pane, attached as the new address. | Notify. |
| `identity-mismatch` | A process holds the recorded ID and start time but runs another executable, or the card moved to another execution. | Verify by hand. Not alive. |
| `unprobeable` | The platform has no process identity, or refused the probe. | Verify by hand. |
| `unknown` | A failed probe, an invalid session or window, or a foreground or console card with no process identity. | Verify by hand. |

`unprobeable` and `unknown` never read as alive, and their `observation_valid` is false. The process identity check is described in [Launch, delivery, and terminal cleanup](launch-and-delivery.md#process-identity). A probe writes no card and does not change the exit code.

## Exit codes

The no-mode form exits 1 when it lists at least one error and 0 when it lists none, with or without warnings. With `--json`, `exit_code` is the same number. `delivery` and `overlap` use this table:

| Code | Meaning |
| --- | --- |
| 0 | The check completed and needs no action (`pass`) |
| 1 | The check completed with findings (`fail`, `review-required`, or `action-required`) |
| 2 | Argument error |
| 3 | Git, repository, ref/ancestry, output-limit, or internal error |

An incomplete check never reports PASS. With the global `--json` (see [JSON output](json-output.md)), a completed check (`pass`, `fail`, `review-required`, `action-required`) is one object and a trailing newline on stdout with stderr empty. A check that could not finish (exit 2 or 3) writes nothing to stdout and the error object to stderr, `{"error":{"code":"check_<kind>","message":...}}`, where `<kind>` is the former `error.code` with `-` written as `_`; `usage` is the code of an argument error.

## Delivery

`--commit` defaults to `HEAD`. Base must be an ancestor of the target. `diff_check` is equivalent to `git diff --check` with `core.quotePath=true`. Physical line counts come from commit blobs: a last line without a trailing newline still counts as one line.

- Added or copied files with more than 1000 lines go in `added_over_limit`.
- Modified, renamed, or type-changed files whose base count is at most 1000 and whose target count is more than 1000 go in `crossed_limit`.
- Deletes are ignored. Rename and copy keep `base_path` as the old path.
- Non-blob tree entries such as gitlinks are excluded from line counting. A type change from a non-blob entry to a blob uses zero base lines.
- Kander does not classify source versus generated files. Any line-count candidate yields overall `review-required` (unless `diff_check` failed, which is `fail`). Agents record a disposition per candidate.

Status precedence: `error > fail > review-required > pass`.

JSON top-level fields, and only these: `schema_version` (1), `check` (`delivery`), `status`, `base_commit`, `target_commit`, `diff_check`, `added_over_limit`, `crossed_limit`, `error`. `diff_check` has `status` (`pass` or `fail`) and `diagnostics`. Each candidate has `status`, `path`, `base_path`, `base_lines`, `target_lines`. Empty arrays encode as `[]`. `error` is `null`: a check that could not finish has no result object.

## Overlap

`--head` defaults to `HEAD`. The command resolves source and head, computes the merge base, and intersects the changed paths of both sides. Rename and copy contribute both the old path and the new path. Status precedence: `error > action-required > pass`.

JSON top-level fields, and only these: `schema_version` (1), `check` (`overlap`), `status`, `merge_base`, `head_commit`, `source_commit`, `paths`, `error`. Empty `paths` encode as `[]`.

## GitPath

Every `path`, `base_path`, and `paths` element is `{"utf8": <string-or-null>, "base64": <string-or-null>}`. Valid UTF-8 uses `utf8` and `base64: null`. Invalid UTF-8 uses RFC 4648 standard base64 and `utf8: null`. A missing `base_path` is JSON `null`. Sorting and set comparison use the raw Git path bytes before encoding.

## Human output

Without `--json`, en / zh-CN / zh-TW / ja / ko catalogs print a short report. Untrusted paths and diagnostics are escaped onto one terminal line: newlines, ANSI ESC, C1 controls, and other non-printing runes cannot inject extra rows or sequences. `--json` is honored even when it appears after another argument error, so recognized usage failures still emit the error object.
