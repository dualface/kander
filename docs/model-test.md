# Composite state model test

`internal/board/model_test.go` runs the real board commands over private board copies and walks the abstract states they reach. A state with no way to `done/` inside the search bounds is a dead end. Every dead end must be on the allow list, and every entry on the list must still exist. A new transition that strands a card fails the test.

The [board search](../internal/board/model_test.go) checks concrete executions up to the depths below. Its allow list applies only to the chosen operations, seeds and state keys. The separate [workflow progress proof](formal-verification-unified-progress.md) constructs continuations under stated assumptions. The [production refinement model](formal-verification-unified-refinement.md) covers service and client transitions beyond the board search, including lease changes and recovery.

`TestModelCompositeStates` re-executes the test binary to run the search in a
child process, selecting only that test and omitting `-test.testlogfile`.
Otherwise the search's millions of file operations produce a multi-gigabyte
testlog, which `go test` reads into memory to calculate the test cache key and
stores in the build cache. The parent reads `KANDER_MODEL_DEPTH` before starting
the child so default and full mode keep distinct cache keys. The small searches
in `model_meta_test.go` still run in the original test process.

The child inherits the environment, including `TMPDIR`, `TMP` and `TEMP`, and
uses the remaining parent timeout with time reserved for reporting its failure.
With `-timeout 0` it has no timeout. Its output is forwarded immediately, so `-v`
shows each scenario line when that scenario ends. A failed verdict, panic or
timeout fails the parent test with the child's output. Child execution does not
contribute to coverage reported by `-cover`.

## Terms

- **Operation**: one supported command or launcher step, one `modelOp` in `model_ops_test.go` or `model_ops_review_test.go`. Names carry a prefix: `L` launcher, `X` executor, `H` human, `T` terminal move, `U` card update, `R` review, `F` completion tail.
- **Abstract state**: the state key (`modelFacts.key`). Revisions, identifiers and time stay out of it, so two paths that differ only in those reach one state.
- **Exit**: an operation path to a finished card. Archive and trash are never part of the exit.
- **`F.done`**: complete the remaining launch and execution steps, satisfy review obligations and attempt the completion gate.
- **`F.doneOwing`**: a plain `move done` of a card the operation history says owes a review, with only a rebind before it. The operation never pays the debt, so the search also asks the gate while the debt is open. `F.done` settles first and only sees what stays after that.
- **Debt**: a review the operation history owes (`modelDebt`). A dropped required batch writes one where the operation runs. Neither the gate, the recovery record, nor a drop obligation decides it, so a change that stops writing one of those still leaves the debt. Only a closed batch the plan did not hold when the debt arose pays it.
- **Seed**: a named path of operations. The search starts at the state a seed reaches, because most dead ends sit deeper than the search bound. Depth counts operations from the seed.

## Modes

| Mode | Selected by | Single card |
| --- | --- | --- |
| default | `go test ./...` | explore 3, exit 2 |
| full | `KANDER_MODEL_DEPTH=full` | explore 4, exit 3 |

On v2, the release gate `release-gate.yml` runs the default mode on every run, in the `Shard tests` step of the ubuntu shard that holds `internal/board`; the daily `distributed-checks.yml` job does not run it. The shard plan `.github/release-gate-shards.json` decides which shard that is ([Release gate shards](release-gate.md)), and ubuntu runs the package whole, in a call of its own. The macOS shards run `internal/board` with `-skip '^TestModelCompositeStates$'` (the plan's filter), so the small searches and the subprocess tests of `model_subprocess_test.go` still run there. The Windows shards run the other tests of `internal/board` with `-skip '^TestModel'`: the search and the small searches of `model_*_test.go` have no Windows-specific code path, so their result does not depend on the platform. `platform-checks.yml` runs the model tests only in its `model-full` job, in full mode on Linux; `-run TestModel` there covers the search and the small searches of `model_meta_test.go`. Its `test` jobs on Linux, macOS and Windows do not run them; the platform-specific file, lock and process behavior is covered by their other steps. The test logs one line per scenario as soon as that scenario ends, with its `states`, `expanded` and `seconds`. The `model-full` step runs with `-v`, so the CI log shows these lines at once, also in a run that times out.

### Skipping the search

The search only exercises the board commands and what they import, so a change outside the test dependencies of `./internal/board` cannot change its result. `scripts/model-test-scope.sh` decides whether the search runs. It runs in the `model-full` job of [platform checks](../.github/workflows/platform-checks.yml) (pushes to `main` and `develop`, plus pull requests), which checks out the full history for it. The v2 release gate does not use it: the gate always runs the search. It writes `run=true` or `run=false` to the step output and one line with the reason to the log and the job summary.

- A ref listed in `FULL_REFS` always runs the search: `platform-checks.yml` lists `main`, `develop` and `v2`. A push prints the files changed since its previous commit for reference only.
- Elsewhere the script takes the files changed between a base and `HEAD`. The base is `MODEL_BASE` when a `workflow_dispatch` caller supplies one (a full 40- or 64-digit lowercase hex commit ID; any other value runs the search — `platform-checks.yml` currently triggers only on `push` and `pull_request` without a `workflow_dispatch` input), the base of the pull request, or else the merge base of `origin/v2` and `HEAD`.
- It computes the dependency set at that moment with `go list -test -deps ./internal/board`, so there is no list to maintain. A changed file counts when it is below the directory of a package of that set, including `testdata` and `go:embed` files.
- `go.mod`, `go.sum`, the workflow file that runs the script, and the script itself always count.
- When a changed file counts, the search runs. When none does, or nothing changed, `model-full` skips its step. The job still ends with success.
- When any step fails (no merge base, too little history, `go list` fails), the search runs and the reason names the failed step.

The dependency set follows the imports, so a change of the runner image does not start the search. That is why the release gate always runs it.

Without a memory directory the search is much slower. When the default mode still ran on every platform, the four passing `platform-checks` runs after commit 9c4341e (41285615796, 41394355819, 41394364238 and 41399684333) measured these model step times:

| Job | Mode | Minutes |
| --- | --- | --- |
| `test (ubuntu-latest)` | default | 5.0 to 6.5 |
| `test (macos-latest)` | default | 10.3 to 16.2 |
| `test (windows-latest)` | default | 61.5 to 83.7 |
| `model-full` (Linux) | full | 12.8 to 27.6 |

Windows takes 10 to 16 times as long as Linux in the same run, and one commit can vary widely: on commit 66c6b4b, Windows took 61.5 minutes in run 41399684333 and reached the earlier 90-minute limit in run 41399815626. Run 41363725793 also reached that limit. These times are why the `test` jobs of `platform-checks.yml` no longer run the default mode. The current [v2 release gate](../.github/workflows/release-gate.yml) runs the search on Linux. The [daily distributed checks](../.github/workflows/distributed-checks.yml) omit it. The historical full-mode runs approached the 30-minute timeout.

After the SQLite single-store cutover, the search runs entirely in memory using `:memory:` SQLite stores (`memBoard` in `model_world_test.go`) keyed by virtual `/mem-model/...` roots (`worldRoot`). Each world is serialized and cloned via `sqliteSerializer.Serialize`/`Deserialize` over a reusable connection pool (`pooledMemDBs` in `model_snapshot_test.go`), avoiding on-disk board files and `/dev/shm` sync overhead. Expansions run across a multi-process TCP worker pool (`TestModelWorkerProcess`), dropping each cloned store as soon as its state is known and expanding at most `modelBatchSize = 64` states between merges.

## Reading a failure

- `unlisted dead end in <scenario>`: the search found a state with no exit that no allow list row covers. The failure prints three lines:
  - `path`: the operations from the seed.
  - `state`: the abstract state.
  - `why`: the reconcile result of the state, the tail result of each card, and the reconcile result after the tails.

  Replay the path by hand with the commands that the operations in `path` name (`cli` on each `modelOp`). When the state really has no exit, fix the transition. When the new transition is deliberate and the fix is a later card, add a row. When the state has an exit that needs more operations than the bound allows, teach `F.done` that step.
- `DE-nn: another row covers every state of this row`: two rows overlap. Narrow one of them, so a repair of either dead end stays visible.
- `DE-nn: the model no longer reaches this dead end`: a change removed the dead end, or moved it out of the bounds. When the fix is deliberate, remove the row. When it is not, a seed no longer reaches the state.
- `<invariant> after <operation>`: a transition broke an enabled invariant.
- `F.doneOwing: the gate does not name <item>`: the card owes `<item>` by the operation history, and the done gate refused it for another reason. The gate stopped asking for that obligation, or an operation stopped writing its record. When the gate passes, the failure is `I11 after F.doneOwing`.
- A directed test named `TestDeadEnd...` in `internal/launch` or `internal/board` fails: the launcher dead end it reproduces is gone. Remove the test and its row.

A failure that says `model infrastructure` is a defect of the test itself, not a board refusal.

## Adding a transition

1. Add one `modelOp` that calls the same board function as the command. Give it a guard that reads `modelFacts`, and return the board's error unchanged: an error means the command refused.
2. Add any new fact the transition depends on to `memberKey` or `reviewKey`. An operation that owes or pays a review writes it in `modelDebt` too. A fact outside the key merges states that behave differently.
3. Allocate identifiers with `nextID` and `nextCommit`, so one path gives one set of identifiers in every run.
4. Add a seed when the new state sits deeper than the bounds.
5. When the card repairs a dead end, remove its row. Every row of `modelInvariants` carries an active `check` (`modelInvariant` has no `owner` field); add any new invariant with its `check` directly.
6. Run `go test ./internal/board -v -run TestModel` and `KANDER_MODEL_DEPTH=full go test ./internal/board -v -run TestModelCompositeStates`; without `-v` a passing test hides the scenario lines. Compare the `seconds` of each scenario with the same command before the change. A change that slows the search slows the ubuntu shard of `release-gate.yml` that runs `internal/board`, whose `go test` call has the plan's 30-minute timeout and whose estimate may need a new plan ([Release gate shards](release-gate.md)), and the full mode, which is near its 30-minute limit.

`R.dropRequired` drops a required batch with no decision, from the seed `dropped-required`, which `R.planChainedRequired` builds. `R.dropBatch` drops an N/A batch.

An operation that always strands a card, or that only exists to reach one dead end, sets `narrows`, so the search does not expand everything behind it.

A state only an old binary reaches has an operation with `seedOnly`: a seed can start there, and the search never tries it. `U.oldReclaim` is one. On a card with stored links it breaks I2 and I3 by construction, so I3 skips a card that was already off its chain. On a card with no stored link, the seed `old-start-reclaim`, it is the reclaim the synthesized prefix reads, and I12 requires that card to stay on its chain until its first stored link. The operation records that case where it runs, so I12 does not read the mark it proves. `U.oldStrayRun` is another: it writes a run in a batch outside the plan, which breaks I6 until `R.resolveBatch` accepts the batch, so I6 skips a world that holds such a run. `U.oldStart` writes the card and the schema 1 attempt of a 1.0.0 start, and `U.oldTakeover` changes `OWNER`, `SESSION` and `WINDOW` on that card with no record. The seeds `old-start` and `old-takeover` start there, and `X.firstWindow` and `X.firstSession` make the first ledger write. The state key holds `stored`, so a card before its first write and the same card after it stay two states.

## Allow list and invariant registry

`model_registry_test.go` holds both.

- `modelDeadEnds` is empty, and `TestModelRegistriesAreComplete` keeps it empty. A row names one known dead end, with its owner card and its evidence class: `model` (the search reaches it), `directed` (a directed test reproduces it), or `outside` (neither reproduces it). Rows are ordered: a state can show two causes, and the first row that covers it names it. Every `model` row must be needed: the test removes each row in turn and fails when no state turns unlisted, so one row cannot hide another.
- `modelInvariants` has one row per invariant. Every invariant is enabled and has a `check`, which receives the facts before and after one transition. I10 reads the batches, closures, drop obligations and recovery records itself and shares no check with the done gate, so it fails when that gate lets a card through. I11 reads only the debts, so it also fails when a reset stops writing its record. Removing the gate's drop check alone lets no card through, because the seal check keeps the plan unsealed, and `F.doneOwing` fails instead: the refusal no longer names the debt.

`model_meta_test.go` (`TestModelRegistriesAreComplete`) keeps both tables honest: it requires `modelDeadEnds` to stay empty, verifies that every directed test exists, and requires every row of `modelInvariants` to have a non-nil `check`. It also proves that the verdict fails on a removed row, on a repaired dead end that stays listed, and on an injected dead end.

## Limits

- The model excludes wall-clock expiry.
- Real Git verification is tested separately.
- Launcher steps run as the board functions the launcher calls. Container and process effects are the `executor` flag of the model; `internal/launch` covers the real order of those steps. `L.fail` makes the judgement of a late failure, and `L.closeFailed` stands for a failed close. `H.adopt` opens only for an executor the probe confirms: `X.exit` stands for `stopped` and `X.probeLost` for `unknown`, and both leave a takeover. `internal/launch` covers the real probe.
