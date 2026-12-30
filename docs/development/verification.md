# Verification

For a diff containing only Markdown rules or documentation, follow the [repository exception](../../AGENTS.md#repository-rules). All remaining sections apply to other changes.

## Go checks

Use the Go version declared in [go.mod](../../go.mod) or newer. Check that `gofmt -l` lists no changed Go files. Run the full suite at the module root before committing. Windows-specific tests skip on other platforms.

```sh
go test -timeout 30m ./...
```

`-timeout 30m` replaces Go's default 10 minutes per package. The package `internal/board` runs the state model search ([Composite state model test](../model-test.md)), which takes about 6 minutes on a Linux CI runner and about 22 minutes on a macOS runner, and longer on a loaded machine.

Run vet for Linux, macOS and Windows on the delivery commit before integration. A test file without a build constraint can call a Unix-only helper and pass on Linux while breaking Windows vet. For example, `defaultPayload` in `internal/menu/menu_harness_test.go` is Unix-only.

```sh
GOOS=linux go vet ./... && GOOS=darwin go vet ./... && GOOS=windows go vet ./...
```

For a quick check during development, target a package.

```sh
go test ./internal/fs
go test ./internal/config
```

## Web checks

For changes to `web/`, the Web API or Web catalogs, use Node 22 and run the following from the repository root. When a change affects the bundle, run `npm run build` in `web/` before checking the distribution and commit the generated files under `internal/web/dist/`. See [embedded assets](../web-ui.md#frontend-build-and-embedded-assets).

```sh
(cd web && npm ci && npm run typecheck && npm run test && npm run check:dist)
```

## Specialized checks

Run the dsh plugin tests on POSIX with Node 22 or later from `integrations/kander-dsh/`.

```sh
node --test "test/*.test.mjs"
```

Run the formal check at the repository root with elan and the Lean version from `formal/lean-toolchain`. It builds the Lean project, audits axioms, compares outputs regenerated in a temporary directory and tests `internal/statemachine` without rewriting the repository.

```sh
scripts/formal-check.sh
```

The read-only Python tools in `scripts/production-stats/` and `scripts/execution-tokens/` use only the standard library and run outside `go test`. Run `python3 -IB -m unittest discover -s scripts/execution-tokens` for execution token measurements.

For native Windows verification follow the [Windows host rules](platform.md#windows-host). For terminal definitions, include the [live test results](../terminal-definitions.md#submitting-a-new-terminal-definition).

## Test isolation

Use temporary directories. Never rewrite the user's real board or `$HOME` configuration. There is no coverage threshold.

Packages whose test binaries link `internal/launch` must end `TestMain` with `os.Exit(testtemp.Run(m))`, which uses a private directory below the resolved `/tmp` instead of the inherited `TMPDIR` on Linux and macOS, as enforced for all linking packages by `internal/testtemp`'s `TestLaunchTestBinariesUseTestTemp`.

Follow the [verification procedure for servers and workers](../../rules/snippets/verify-kander-server.md) before running a test server or worker.

### `internal/board/boardtest`

Review evidence fixtures for the tests of packages that consume the board (a plan, a published run, one assigned finding), built with the exported board entrances only.

### `internal/testassert`

Shared test-only assertion helpers (`NoErr`, `Err`, `Eq`, `NotEq`, `True`, `False`, `CheckEq`, `ErrOf`) used across `_test.go` suites.

### `internal/testkit`

Shared test-only Git repository and command-isolation fixtures (`git.go`, `testkit.go`) used across `_test.go` suites.

### `internal/testtemp`

Imported only by `_test.go` files and called as `os.Exit(testtemp.Run(m))` in `TestMain`. On Linux and macOS it creates a private `ktmp-*` directory below the resolved `/tmp`, ignores the inherited `TMPDIR`, and sets `TMPDIR` for the test binary and children that inherit its environment. Re-executed test binaries reuse the directory through `TESTTEMP_DIR`, and the owner removes it after the tests. On Windows it only runs the tests. A guard requires every test binary that links `internal/launch` to call it.

## Continuous integration

Verify locally before delivery. Task branches integrate without waiting for routine CI. Use the release gate before merging a change with macOS or Windows risk.

- [Distributed checks](../../.github/workflows/distributed-checks.yml) run on pushes to `main` or `v2-distributed-execution` and pull requests to `main`. Ubuntu checks route coverage, `gofmt -l`, vet and the `cmd/kander` build for Linux, macOS and Windows. The repository uses no cgo, so a single runner can check the code and test files for all three platforms.
- The same workflow runs platform-neutral tests from `scripts/platform-test-packages.sh --linux-only`, the dsh plugin tests and the dry-run and pull request tests for `scripts/sync-winget.sh` (`TestWinget*` in `./scripts`, failing if none match). The `retirement-boundary` job checks upgrades, standalone execution and shared handoffs.
- [Platform checks](../../.github/workflows/platform-checks.yml) run selected tests natively on Linux, macOS and Windows for pull requests and pushes to `main` and `develop`.
- [Formal checks](../../.github/workflows/formal-checks.yml) verify Lean proofs and generated kernels on pushes and pull requests to `main` affecting the formal project, generated machines, formal scripts or the workflow.
- [Web checks](../../.github/workflows/web-checks.yml) run the [Node 22 commands](#web-checks) on Ubuntu for each push and pull request to `main` and for `workflow_dispatch`.

### Release gate

The [release gate](../../.github/workflows/release-gate.yml) runs the full suite before release. Use `gh workflow run release-gate.yml --repo dualface/kander --ref <branch>` with the intended branch, or push the commit under `release-gate/` with `git push origin <commit>:refs/heads/release-gate/<name>`.

- Ubuntu runs `go test ./...` with the model search and separate race shards.
- macOS and Windows run OS packages selected by `scripts/platform-test-packages.sh`. macOS skips only `TestModelCompositeStates`. Windows skips all `TestModel` tests in `internal/board`. The native jobs follow [the shard plan](../../.github/release-gate-shards.json) described in [Release gate shards](../release-gate.md).
- Each `go test` goes through `scripts/go-test-json.sh`. Jobs upload `go test -json` streams and per-test timings in `test-json-*` artifacts.
