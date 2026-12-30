# Agent guide to pull requests

Use this guide when preparing or reviewing a change for upstream Kander. Start with [AGENTS.md](../AGENTS.md) and the [contribution process](../CONTRIBUTING.md). Follow the linked development notes for the areas you touch. You can use the Git, Go and Web checks below in a fork without a Kander installation.

## Before editing

- Confirm the upstream repository and fetch its `main` branch. Search existing issues, PRs and recent commits for the same behavior. Check for work in progress before building a second implementation.
- For a feature or changed default, find the agreed issue. Record who initiates the operation, what the user observes, which value wins for existing installations and what is out of scope. If a product decision is missing, raise it before coding.
- Reproduce the problem on the base. Trace the user action through the owning package, callers, persisted state, output and cleanup. Check for a shared implementation and document why it belongs there. Keep unrelated cleanups separate.

For example, when a background command flashes a window, inspect the shared process constructor, the caller's platform flags and the interactive launch path. A passing test of one Git invocation only covers that invocation.

## Verify the change

Use `upstream` below for the remote pointing at `dualface/kander`. Substitute its actual name. Run from the repository root and check the final branch diff, including generated changes.

```sh
git fetch upstream main
git diff --check
git diff --cached --check
git diff --stat upstream/main...HEAD
git diff --check upstream/main...HEAD
git status --short
git rev-parse HEAD
```

**Markdown rules or documentation only** — Check changed links, heading fragments and examples. Skip automated tests, vet and PMQA. A script, fixture, generated asset or any other non-Markdown change ends this exception.

**All other changes** — Run the [repository checks](development/verification.md#go-checks) and the relevant checks below. For a fix, run the regression test against the base with only the test added, then against the fix. Record the failure that proves the bug and the passing result. A build alone cannot demonstrate a behavior change.

| Change | Evidence to collect |
| --- | --- |
| CLI, public API or persisted state | Exercise each affected caller. Check text and JSON output, notice codes, errors, help, compatibility and any migration. Follow [CLI contracts](development/cli.md) and [storage requirements](development/board.md#storage-and-upgrades). |
| Configuration, TUI or Web | Check a missing key, invalid input, global and project values, save and reopen. Verify labels, grouping and behavior in each affected UI. Run [Web checks](development/verification.md#web-checks) for Web-facing Go fields and catalogs too. |
| Launch, resume, takeover or dismissal | Run the changed lifecycle in an isolated real terminal. Check the actual executor, completion report, busy or blocked state, failure and retry, identity and cleanup. Show that unrelated sessions survive. For a new backend, include the [terminal definition evidence](terminal-definitions.md#submitting-a-new-terminal-definition). |
| Processes or OS-specific behavior | Exercise the affected path on the target OS. Check interactive and background callers and existing process flags. Distinguish native results from cross-builds and vet. See [platform rules](development/platform.md). |
| Dependencies | Explain the minimum Go version, transitive changes and affected callers. Include the relevant module diff and compatibility evidence. Flag toolchain or platform changes for agreement. |
| Formal machines, dsh or utility scripts | Run the [area-specific checks](development/verification.md#specialized-checks). Regenerate affected outputs using the owning tool and inspect the diff. |

Use a temporary checkout, isolated configuration, client home and data directory for live tests. Protect the user's running services and sessions. Follow the [server and worker isolation procedure](../rules/snippets/verify-kander-server.md) when a test needs them.

## Review and submit

1. Inspect the entire diff against upstream `main`. Verify the behavior through the production entry point. For example, an executor that runs `move done` must be able to finish its checks and report before its terminal closes. A test of a saved switch cannot show this.
2. For non-Markdown changes, obtain an independent **PMQA** review of the final change. Give the reviewer the agreed behavior, base, head, test results and gaps. Ask them to check acceptance, regressions, package boundaries and missing tests. Follow the installed workflow where available. Without Kander, have a second agent or contributor review the same diff against those criteria. Record who reviewed it, the findings and their disposition in the PR. A self-check does not count as independent review. Security is N/A in this repository.
3. Resolve blocking, high and medium findings and verify the fixes. List remaining findings with their impact. If verification or independent review is pending, mark the PR as draft and say what is missing.
4. Use the [PR template](../.github/PULL_REQUEST_TEMPLATE.md). Give commands, platforms, results and the tested SHA. Separate observed results from inferences and untested cases. Remove credentials, private paths and unrelated session output from evidence. Recheck the current head after any update.
