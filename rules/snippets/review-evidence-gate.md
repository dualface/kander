# Review Evidence Completion Gate

## Review Evidence Completion Gate

- An execution cycle is one claim of a card, identified by its task ID, `STARTED_AT`, and the producer-owned unique claim identity in `LIFECYCLE_DECISION`. Manual `move working --owner` and `start` each create a fresh identity, including a retry after start rollback; `resume --agent` preserves the identity and timestamp; cards without a claim identity keep the legacy task-ID plus `STARTED_AT` digest.
- New batch requirements contain exactly the two keys `PMQA` and `Security`; creating a four-key or six-key batch is rejected, while reading, same-ID retries, and close still accept exact two-, four-, and six-key objects. Existing originals, role order, hashes, runs, and closure evidence keep their identities; schema_version stays 1.
- Active execution cycles require an explicit review plan before `move done`, even when REVIEWS is empty or no reviewer ran, recording each role as required or N/A with an actual reason and rule basis.
- A card started after the residual ledger's activation also needs its completion record before `move done` (`snippets/commands/residual.md`); `move done` refuses with `board.residual_record_required` until `kander residual record` wrote it.
- A plan has at least one batch, and a card belongs to at most one plan per cycle.
- **Creating a plan.** Create one plan for the executing card in `working/` or `review/`. A supervised final executor includes all predecessor contracts in the review context. No batch runs before the plan exists.
- **Sealing.** A plan with any required role starts unsealed. After the last batch closes, seal the plan before completion. The explicit N/A plan in `snippets/review-not-applicable.md` starts sealed.
- **The batch chain.** The plan names the first batch before its first run. Each later batch is appended with `extend-plan` after its predecessor closed and before its own first run (`extend-plan` never adds a batch that already ran to the chain; such a batch has only the resolution of `snippets/review-recovery.md` "Unplanned Batches"). A plan created with several batches must be continuous: each base equals the target of the batch before it. A run whose batch is outside the plan of the card is refused before the batch exists, and a plan is refused when the card already has a run outside it.
- **Closing.** Closing a batch requires it to be planned and the worktree clean at its final target; `review advance` also requires a planned batch. Fix rounds advance the batch's runtime target and, in the same transaction, its recorded plan target, plan revision, and the card's `reviews/plan.json` copy.
When rewritten, `rebased_base` compares the complete patch of base..closed final target with the replayed range. A plan whose recorded target lags the runtime batch (legacy boards) fails `check` and `move done` with both SHAs; `review progress` reports `plan_target` and `batch_target`, and `review extend-plan` with `sync_targets` aligns the record. Completed historical cards without a plan stay readable as legacy-untracked, never as an invented PASS.

Controlled review evidence commands, all under the single review entry:

```text
kander review open <absolute-CWD> <task-id> --role <ROLE>=<requirement>...
kander review plan <absolute-CWD> <absolute-plan.json>
kander review extend-plan <absolute-CWD> <absolute-extension.json>
kander review assign <absolute-CWD> <absolute-assignment.json>
kander review disposition <absolute-CWD> <absolute-author-record.json> <expected-card-revision>
kander review dispose <absolute-CWD> <run-id> [--file <JSON>]
kander review interpret <absolute-CWD> <absolute-interpretation.json>
kander review map-legacy <absolute-CWD> <absolute-map.json>
kander review abandon <absolute-CWD> <absolute-abandon.json>
kander review aggregate <absolute-CWD> <batch-id>
kander review advance <absolute-CWD> <absolute-advance-request.json>
kander review close <absolute-CWD> <absolute-close-request.json>
kander review finish <absolute-CWD> <batch-id> [--basis <ROLE>=<text>]...
kander review skip <absolute-CWD> <task-id> --reason <text> [--base <full-SHA>] [--requirement-decision <ROLE>=<decision-id>]...
kander review progress <absolute-CWD> <task-id>
```

- Plan, interpretation, assignment, author originals, generated disposition, and closure artifacts are producer-owned reviews attachments that ordinary update cannot replace. The `fix_commit` of a `fixed` record must stay in the history of the batch, because closing checks it against the batch target and the conclusion commits.
- Check and completion use the same structural validator: a valid plan awaiting conclusions is pending, a legacy active card without one needs requirements, and malformed evidence, wrong identities, missing copies, or stale closure bindings are errors. Done additionally requires a sealed plan, coverage of the current cycle, all required successful role conclusions, author coverage, and every batch closed at its final target. Explicit N/A is valid; empty indexes, all failed runs, empty conclusions, an arbitrary old role PASS, and partial publication are not.
- Review closure validates Git in the review layer and stores evidence bound to the final target; the board revalidates structure and bindings without interpreting Git or claiming integration. Authorization, actual source-branch delivery, and final Git verification stay separate mandatory duties. Inspect progress through `review progress`; never fabricate a semantic PASS to make check succeed. For a non-Git project with every role explicitly N/A, base and target_commit may be `N/A` and closure records Git as not applicable; a required role still needs real commit targets.
- `review advance` and `--advance-file` refuse to move a batch target while an assigned finding has no author disposition; mechanical items need one too. The error names each task, run, and finding. Finish those fix rounds first.
- Recovery cases (parallel runs, an old execution cycle, dropped or owed reviews, an unplanned batch, a member that left, a report that awaits interpretation, `Git ancestry` refusals, historical four-role batches) are in `snippets/review-recovery.md`.

## Archived Review Evidence

- Task-bound `kander review` uses one `--task` flag before positional arguments; its run/batch and retry protocol is in `snippets/commands/review.md`, and using the command does not require the optional review workflow.
- Each directory card retains immutable `reviews/<run_id>/` originals, sidecar, and manifest. REVIEWS is a machine-owned section with one JSON line per run (run/batch/role/execution status/base/commit/predecessor and a relative report path). `update` cannot modify it or its attachments; never replace originals with summaries.
- Archiving cleans up automatically. Anything still shared with another card stays until that card is archived too. The card body and its `REVIEWS` index stay, a per-card receipt lets `check` tell removed evidence from damage, and `move` reports what was removed. A cleanup that fails never undoes the archive; the next archive resumes it.
- `check` reports missing or conflicting intents, incomplete publication, index/manifest/hash mismatches, language or member conflicts, and broken predecessor chains; it never infers PASS from prose. A failed run with complete evidence stays a recorded failure. After an interrupted publication, retry with the same run ID; the retry never reruns the reviewer.
