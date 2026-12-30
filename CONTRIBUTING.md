# Contributing to Kander

Kander 2.x development targets [`main`](https://github.com/dualface/kander/tree/main). You can build and test a checkout without installing Kander or connecting to the maintainers' board.

## Before you write code

Search [issues](https://github.com/dualface/kander/issues), [pull requests](https://github.com/dualface/kander/pulls) and recent changes on `main`. If someone is already working on the problem, share your reproduction or missing test case there.

- **Small fixes and documentation** can go straight to a pull request. For a bug, include the steps that reproduce it, the expected result and the actual result.
- **New features and changes to defaults or public behavior** start with an issue. Describe the user's workflow, the proposed behavior, what happens to existing installations and what stays unchanged. Agree on those points with a maintainer before implementing.
- **Using a coding agent?** Give it the agreed scope, [repository rules](AGENTS.md) and [agent contribution guide](docs/agent-contributing.md) before it starts. Read its diff and verify the claims in the PR yourself.

For example, a proposal to close a task's terminal should say who closes it, whether the setting applies to running sessions and how the agent can still deliver its final report.

## Prepare a pull request

1. Work on a topic branch based on the latest upstream `main`. Keep one independently reviewable change per PR. Use English for commits and repository documentation. Leave all README variants to the maintainer.
2. Include a regression test for a bug fix. Update any affected command contracts, translations, documentation and generated assets in the same change.
3. Follow the [checks for your change](docs/agent-contributing.md#verify-the-change). For Markdown rules or documentation alone, check the diff, links and examples. For code, include the tests and independent review evidence. Report any check you could not run and why.
4. Target `main` and fill in the [PR template](.github/PULL_REQUEST_TEMPLATE.md). Include the commit you verified. Keep the PR in draft while required checks are missing or failing. If a failure also occurs on the base, include the command and both results.

## During review

Update the same branch when addressing feedback. Check for changes on upstream `main` and rerun affected checks after resolving conflicts. Explain which feedback you addressed and what remains open.

Sometimes a maintainer will adapt a contribution to changes already in progress. In that case we may implement the design on the current architecture, credit the contributor and link the original PR when closing it.
