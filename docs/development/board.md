# Cards, storage and workflow

## Storage and upgrades

- **Automatic Storage Upgrade Constraint**: Any format change to `project.sqlite`, `events.sqlite`, or the server data directory layout must include an automatic migration executed when the online server starts, reporting progress through `<data>/startup-progress.json` and leaving old data intact on failure; never require operators to run a command to complete a version upgrade. Failure recovery (such as resetting a corrupt `events.sqlite`) may remain a manual command.

- The server owns `projects/<name>-<hash>/project.sqlite` under its data directory; legacy v2-beta `projects/<name>-<hash>/board/` directories are migrated automatically when the online server starts (with offline `kander server maintain --project NAME --maintenance` kept as an optional manual command). The client resolves the project binding from configuration. `KANBAN_DIR` and the main worktree’s `kanban/` can identify a legacy v1 import source.

- Client runtime state lives below the private client home. The server stores each project’s board in `project.sqlite` under its data directory. A legacy local board is explicit migration input only; never commit it or write it into the project `.gitignore`.

## `internal/board`

Per-project SQLite WAL board engine (`project.sqlite`: `Store`, `Tx`, `ReadTx`, `tasks`, `tasks_fts` FTS5 trigram index, `task_documents`, `group_documents` for internal control and legacy evidence, and service control tables), revisions/CAS and single-transaction controlled updates and lifecycle commands, the residual ledger (`residual*.go`: completion records, triage records, the done gate and the review snapshot), review run/batch identity, originals, per-card publication indexes and integrity checks, audit of legacy batch records, the execution ledger (execution records, immutable transitions, and the transition entrances that alone write `OWNER`/`SESSION`/`WINDOW`), start attempts and success/rollback originals, read-only v1 board directory importer (`ReadV1Directory` / `InspectImportCards`), zero-write snapshot export (`ExportSnapshotContext`), single-transaction archive cleanup (`Tx.PruneArchived`: per-card receipts and execution and review records) and review run compaction (`Tx.CompactReviewRuns` / `ReadTx.DryRunCompactReviewRuns`), and private machine-local cache/data path helpers (`CacheRoot` / `EnsureCacheDir` / `EnsurePrivateDataDir` / `PrivateDataPath`).

## Card assessment and metadata

- Card creation is unified as `<task-id>/spec.md`. Protocol 10+ cards carry `- DIFFICULTY:`, `- RISK:`, and `- SCALE:` after `SIZE` (`internal/board/assessment.go`: `AssessmentOf`, `DeriveSize`, `UsesReport`, `CardTextSize`): Kander derives `SIZE` (`large` when `DIFFICULTY` is `hard`/`frontier` or `SCALE` is `L`, `small` when `DIFFICULTY` is `routine`/`standard` and `SCALE` is `S`/`M`), `SCALE` selects the completion documents (`S` uses `SUMMARY`, `M`/`L` use `report.md`), `CARD_REVIEW` is required for `frontier`/`L`/`critical`, and frozen assessment fields can only be raised via contract decision. Legacy cards without the three lines keep the `SIZE` rules and map `large -> hard/high/M`, `small -> standard/low/S` when read through `board.AssessmentOf`. `Entry.Kind`/`TaskSummary.kind` in public snapshots express `SIZE` (the derived `SIZE` for cards with assessment lines; the in-package structural scan leaves Kind empty and attachSize fills it in), and physical form uses `Entry.IsDirectory()`. File cards are read-only compatible; offline `kander server maintain --project NAME` migrates them through the existing transactions inside an explicit maintenance window. Never derive completion gates or models from the directory form.

- Card schema names are English only. Metadata fields are read and written in the card header (`CardHeader`, the text before the first `## ` line), so a body line such as `- RESULT: x` is ordinary text. Cards written before the rename (header line `- 创建时间:` with a time before `2026-09-07 00:00`) are converted to English names in memory by `internal/board/legacy_card.go`, the only file that spells the Chinese names; readers of a card's meaning go through that conversion (`ReadTx.Snapshot`, `NormalizeLegacyCard`), while raw document paths (`ReadDocument`, `reviews/` originals, and v1 import comparison) preserve exact bytes. The v2 server converts at the same entrances, so every card text it sends (`show`, `list`, documents, the `/snapshot` view, `CommittedView`) has English names; `RestoreView` converts once more, which is a no-op for English text, so a client of an older server reads the same fields. The v1 import reads source cards as they are on disk (`DefaultMissingSize`) because the server compares them byte for byte with the source. See [Directory cards](../directory-cards.md#card-header-and-legacy-cards).

## Completion reports

- The CLI `kander move` into `done`/`archived`/`trash` prints a localized reminder plus the completion report template on stderr, prefilled with the task ID, sanitized title, service location, and final card state, followed by the card `LANGUAGE` (or `agent_language`); stdout is unchanged, a config or card read failure only prints a notice, and the TUI moves print nothing. The skeleton in `internal/board/completion_report.go` is pinned to `rules/KANDER-REPORTING-RULES.md` by a test. `cardPreamble` (start, resume and takeover prompts) adds a fixed English report reminder after the rules preamble, whatever the configuration holds, and then the fixed English waiting reminder (`rules/templates/prompt/waiting.md`) after the report reminder and before the SIZE sentence. The service-backed `notify` carries no rules preamble and so no reminder.

## `internal/handoffproof`

Ed25519 host key management, signing, and verification under domain `kander.shared-worktree.v1` (`PublicKeyPath`) used by shared-worktree handoff, stop-write, and finish attestations.

## `internal/workflow`

Shared completion-evidence and member-delivery kernel wrappers (`CompletionAllows`, `Allows`, `Purpose`).

## `internal/next`

Read-only client-only `kander next [--read] <task-id>` guided execution command (opens the session with `remote.OpenOptions{SkipWorkerStart: true}` so it never spawns the credential worker): inspects task state, claim/delivery, handoff/schedule flow state (`handed_off`, `schedule`, `handoff-stage`, `handoff-recovery`, `handoff-finish`, tail cumulative review), review progress/plan/batches, residuals, task integration, and read-only local Git ancestry/HEAD (without fetching) to emit the single next `phase`, bounded English `step` (<= 1500 bytes), exact `commands`, and optional rule `read` target (with `--read` also its text as `read_text`, cut by `rules.Section` from the installed rules root or the embedded copy) across all standalone and shared-checkout columns (recommending `kander review open`/`dispose`/`finish`/`skip`, and the JSON forms only for shared chains and multi-card batches, `--advance-file` when HEAD differs from batch target, `kander deliver` while integration or local target sync is incomplete, and `kander start plan`/`status`/`recover`/`report` for scheduled chains, routing unregistered repositories through `snippets/git-integrate.md`, and handling `claim-missing`); registered by `internal/cli`.

## `internal/review`

The single review gate of `kander review` (invocation and parsing from agent definitions), the client-side short forms for a standalone card (`open.go`, `dispose.go`, `seal.go`, `archive_inputs.go` for `--card-context` and `--advance-reason`, `card_revision.go`), which send the existing requests, embedded protocol/scope/role prompt resources rendered as a separate runtime contract, and closed-batch historical Git verification.

## `internal/statemachine`

Generated decision kernels, one package per machine registered in `formal/` (`zz_generated.go`, `zz_generated_test.go`, `testdata/vectors.jsonl`; never edited by hand), plus the hand-written `vectortest` replay of differential vectors; a kernel imports nothing from the repository, and production code calls only its `Step`, `Initial`, and queries; see [Formal verification](../formal-verification.md).

- `formal/` is the Lean 4 project (version pinned in `formal/lean-toolchain`, no dependencies) holding the state machine definition language, its semantics and generic theorems, the proof obligation template, machine definitions and proofs, the registry, the Go and vector generators, and the axiom audit. It is a development and CI tool, not a Go package: production code and `go test ./...` never need Lean. `scripts/formal-gen.sh` regenerates `internal/statemachine`; see [Formal verification](../formal-verification.md).
