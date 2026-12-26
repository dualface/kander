# Review Disposition and Completion Gate

This document describes Kander's review lifecycle, structured finding management, author disposition tracking, and completion gate verification.

`internal/board` defines the data model, storage parsing, controlled publication, and structural validation; `internal/review` implements CLI commands, Reviewer prompt assembly, and Git verification. The `board` package never depends on `review`.

---

## 1. Overview & Workflow Pipeline

Every active task card must go through an explicit review plan before moving to `done`. Even when reviews are skipped or inapplicable, an explicit record must be sealed.

```text
+-------------+      +---------------+      +-------------------+
| Review Plan | ---> | Reviewer Run  | ---> | Extract Findings  |
+-------------+      +---------------+      +-------------------+
                                                      |
                                                      v
+-------------+      +---------------+      +-------------------+
| Batch Close | <--- | Advance Target| <--- | Author Disposition|
+-------------+      +---------------+      +-------------------+
      |
      v
+-------------+
| Move "done" |
+-------------+
```

1. **Review Plan**: Establish required roles (`PMQA`, `Security`) and batch commit baselines.
2. **Reviewer Run**: An independent agent runs a review, returning a complete report, preferably with structured findings.
3. **Assignment**: Findings are mapped to specific task cards.
4. **Author Disposition**: Task authors fix or verify findings, providing commit SHAs and test evidence.
5. **Target Advance**: The batch target commit moves forward with the fix.
6. **Batch Close**: When all requirements pass or are mechanically verified, the batch closes, unblocking `move done`.

---

### Rejection grounds and the residual ledger

An author record with the status `rejected` may name its ground: `ground: factual` when the finding is wrong, `ground: scope` when it may be right but is not this card's to fix. The field is refused on any other status. When the card enters `done`, the same transaction copies its findings whose latest record is `unverifiable`, `waived`, `deferred`, or `rejected` with `ground: scope` into the project's residual ledger, and a card started after the ledger's activation needs its completion record (`kander residual record`) before `move done`; see [Distributed server](distributed-server.md#residual-ledger).

## 2. Execution Cycles and Plans

Before a card enters `done`, it must have a sealed review plan. An empty review index never implies a pass.

The decisions of this section and of sections 5 and 6 (plan creation, cycle rebinding, dropped required batches, recovery records, member obligations, plan extension, batch advance, view, close, and resolution) are made by the generated decision kernels `internal/statemachine/reviewobligation` and `internal/statemachine/reviewplan`. Their Lean definitions and proofs live in `formal/`; see [Formal verification](formal-verification.md). The board projects its records into kernel states and persists what the kernel accepts; the behavior described here is the same.

### Plan Management Commands

```sh
kander review open <absolute-CWD> <task-id> --role PMQA=<requirement> --role Security=<requirement> [--base <full-SHA>] [--requirement-decision <ROLE>=<decision-id>]...
kander review plan <absolute-CWD> <absolute-plan.json>
kander review extend-plan <absolute-CWD> <absolute-extension.json>
kander review extend-plan --seal <absolute-CWD> <plan-id>
kander review progress <absolute-CWD> <task-id>
kander review --schema
kander review <plan|extend-plan|assign|disposition|dispose|interpret|map-legacy|advance|close|abandon> --schema
```

`--schema` prints that command's fields, required flag, type, closed values, and descriptions (structured JSON with `--json`). It requires no project binding, takes no worktree or JSON file, and does not write the board. All JSON file inputs on `review` evidence subcommands (and `--requirements-file` / `--advance-file` on `kander review`, at most one `-` per invocation) also accept `-` to read bounded JSON from `stdin`. An extension file rejects unknown fields such as `cwd` and `report_language`; those belong on the plan file.

Supply an absolute worktree path as the CWD argument. The client resolves symlinks and cleans the path for local Git checks. For `review plan` the JSON `cwd` must also be absolute and resolve to the same directory. The client compares the resolved paths with `board.SameReviewCWD`, which ignores case and slash direction on Windows and respects case on POSIX. The server stores `project:<id>` in the plan, run and closure evidence so clients can use different local paths for the same project.

`review open` and `extend-plan --seal` are client-side short forms for a card outside a shared chain. They send the same requests as `plan` and `extend-plan`, so the server, the stored plan, and every gate are unchanged.

- `review open` needs a card in `working/` with a live claim and at least one `required` role. The plan ID is `open-` plus the first 32 hex digits of the execution cycle, and the batch ID adds `-b1`, so the same call in one cycle finds its own plan and returns it with `created: false`. The author is the claim owner. The base is the recorded start baseline or `--base`, the target is `HEAD`, and the report language comes from the card. Two `N/A` roles are refused in favor of `review skip`.
- `extend-plan --seal` reads the plan, sends its current revision, and sets only `seal`.

A write of `open`, `plan`, `extend-plan`, `assign`, `disposition`, `dispose`, `interpret`, `advance`, `abandon`, `close`, `finish`, or `skip` that concerns one card returns the new `card_revision`, so the caller needs no `kander show` before its next write.

### Single-Batch Plan Example

```json
{
  "schema": 1,
  "sealed": true,
  "plan_id": "implementation-cycle",
  "author": "executor",
  "basis": "confirmed task and this repository's AGENTS.md",
  "cwd": "/absolute/task-worktree",
  "report_language": "zh-CN",
  "task_ids": ["20260907-example-task"],
  "batches": [{
    "batch_id": "batch-one",
    "task_ids": ["20260907-example-task"],
    "base": "<full-base-sha>",
    "target_commit": "<full-target-sha>",
    "requirements": {
      "PMQA": "required",
      "Security": "N/A: security-role exception in this repository's AGENTS.md"
    }
  }]
}
```

- **Roles**: Standard plans use two roles: `PMQA` and `Security`. Historical four-key and six-key plans remain readable and closable.
- **N/A Handling**: If a role is inapplicable, document the rule basis explicitly (`N/A: <reason and rule basis>`).
- **Non-Git Projects**: When all roles are `N/A`, `base` and `target_commit` may be `"N/A"`. If any role is required, real full 40-character SHAs are mandatory.

### Cycle Rebinding

When `kander move <id> working --owner <agent> --decision <reference>` changes `STARTED_AT`, the plan status changes to `requirements-needed`. A reclaim from `review/` requires `--decision`.
- `kander review progress` outputs `rebind_cycles` for all affected members.
- `extend-plan` re-binds members atomically using `rebind_cycles`. Old runs, failed rounds, and disposition records are preserved.

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 1,
  "author": "executor",
  "basis": "user designated a new OWNER; all review obligations of the card are retained",
  "rebind_cycles": {"20260907-example-task": "<current cycle digest returned by progress>"}
}
```

A rebind after every batch of the member closed starts a cycle no batch reviews. The plan records in `cycle_batch_from` the position of the first batch that can review the new cycle: the first open batch of the member, or the end of the plan. With no batch from that position on, `kander move <id> done` refuses, so dropping that open batch owes the batch again: `kander review progress` lists `cycle-batch:<task-id>` under `pending` and the action `append-cycle-batch` with `task_id`. Append one batch with `extend-plan` and `batch`. A sealed plan accepts this batch only when it names such a member, and the batch stays subject to the ordinary chain rules: `previous_batch_id` is the last batch, and `base` equals its closed target. The batch can run a review, or it can use the explicit N/A path with every role `N/A: <reason and rule basis>`. A rebind while a batch of the member is open owes no new batch as long as that batch stays in the plan, because it closes in the new cycle.

### Cycle Binding of Runs

`run.json` and the sidecar record `member_cycles`: the execution cycle of each member when the run was created. A new closure needs a conclusion run of the current cycle of every member that remains. A run of another cycle cannot close an open batch, and it stays in the batch, so a plan still cannot hide it. This holds for a batch a plan adopted and for a batch that was open at a rebind. `kander review close` refuses with the run, role, member, and batch. `kander review progress` lists `stale-run:<batch>/<role>/<member>` under `pending` and the action `rerun-current-cycle`, and `kander move <id> done` refuses with the same item.

There are two ways out. Run the role on a new commit with `--advance-file` and `--previous-run-id`: the chain may start in the old cycle, and its head reviewed the current one. Or run the role on the same commit and retire the old run through `superseded_runs`. Findings of the old run stay binding on both paths.

A closed batch stays valid: its runs need no current binding. A run with no binding comes from an older binary. It counts as evidence of an open or adopted batch only while the cycle is unchanged, which means the execution chain of the member, with `emptyCycle` left out, names one cycle. This is a breaking change: a run of an old cycle no longer satisfies the gate, and a card that was reclaimed mid-review needs one more review after an upgrade.

### Dropped Required Batches

Dropping a batch with a `required` role does not end that review. The plan records it in `drop_obligations`: the batch, the roles, the members that were in `working/` or `review/`, and the position from which a batch counts. A later drop keeps earlier records. Dropping an N/A batch records nothing.

- A record ends for a member when a later batch names that member, requires the role, and closes. N/A does not count, and a batch without the member does not count for it. An excluded member owes nothing.
- `seal` refuses while a role has no later batch that requires it and names the member. Such a batch may arrive in the same request as the seal. Done still waits for it to close.
- `kander review progress` lists `dropped-review:<member>/<role>` under `pending` and the action `append-required-batch`. `kander move <id> done` refuses with the same item.
- `drop_batches` takes an optional `decision`, the user decision reference, and then records nothing. White space counts as no decision.
- `release_obligation` with `{"kind": "dropped", "task_ids": [...]}` and a `decision` ends a record later. A sealed plan accepts it, and it stays sealed. A member with no record is refused.
- Both `decision` values stay in `plan-history`. As with `--decision`, Kander cannot verify that the user gave them. Neither ends a recovery obligation or the batch a new cycle owes.
- The plan also records in `dropped_roles`, per member, the roles every dropped batch required of it. This record stays after a `decision`, a release, or a later batch, because a reset voids the review evidence. A reset of the member adds these roles to its recovery obligation, so the result does not depend on the order of the drop and the reset.

### Archived records

The executor owns the plan for one task. Historical multi-card evidence stays read-only. Termination preserves the exclusion record and any unresolved evidence until the archive rules permit pruning. See [Review evidence](review-evidence.md).

### Incremental Multi-Batch Planning

For multi-step delivery:
1. Initialize with `"sealed": false` and specify the first batch.
2. After `batch-one` closes, call `extend-plan` to append `batch-two`.
3. Set `"seal": true` on the final batch.

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 1,
  "author": "executor",
  "basis": "previous batch is closed; accepting the next batch's delivery",
  "seal": true,
  "batch": {
    "batch_id": "batch-two",
    "previous_batch_id": "batch-one",
    "task_ids": ["20260907-example-task"],
    "base": "<previous-closed-target-sha>",
    "target_commit": "<next-target-sha>",
    "requirements": {
      "PMQA": "required",
      "Security": "N/A: project rule"
    }
  }
}
```

---

### Batches With No Delivery Commit

A card with no delivery commit (a verification or research card) has no reviewed patch to protect. Its batch is a **no-delivery batch** when all three hold: `base` and `target_commit` are one full SHA, no role is `required`, and the batch is not the non-Git `N/A` batch. Both values are the `HEAD` of the repository at the command's CWD when the plan is made, and every role is `N/A: <reason and rule basis>`.

A batch with a delivery keeps the strict closure checks: `HEAD` of the repository at the command's CWD equals the target, and the worktree is clean. A no-delivery batch closes under these checks instead:

- The target is `HEAD` or one of its ancestors in the repository at the command's CWD (`git merge-base --is-ancestor <target> HEAD`). The check runs before and after the other Git checks of the close. A target outside the history fails with the target and the observed `HEAD`, and nothing is written.
- The worktree may be dirty, and `HEAD` may have moved on, for example because other cards were integrated into the branch of that CWD.
- `review plan` and `review extend-plan` with a `batch` run the same ancestor check when the new batch is a no-delivery batch, so a target taken from another branch fails when the plan is made.

The closure records what it saw. `git.head` still equals the batch target, `git.observed_head` is the `HEAD` of the repository at the command's CWD at close, and `git.no_delivery` is `true`. Both new fields are omitted from every other closure, so closures written before them re-encode byte for byte. Board, `kander check`, and `move done` accept the marker only on a no-delivery batch and only with a full-SHA `observed_head`; the same fields on the closure of a batch with a delivery fail the gate. A closure without the marker stays valid for any batch. Kander versions before this change cannot read a closure that carries the new fields.

In server mode the client runs these Git checks in its own repository at the CWD it was given, because the server never runs Git and stores the plan under the identity `project:<id>`. It sends the closure request together with the evidence, including `no_delivery` and `observed_head`. The server does not trust the marker: board rejects it on any batch that is not a no-delivery batch, so a request built without the client is refused, and nothing is written. The wire protocol version is unchanged. A server of an earlier version rejects the two evidence fields, and the `retarget_batches` field below, as unknown fields.

In a project bound to a repository (a common remote or a local binding), a card whose closed plan consists entirely of no-delivery batches on one full SHA (from the first batch through the last non-void batch) and that has published no delivery beyond the baseline completes from `working/` without a final integration receipt, matching an explicit `N/A` plan. Publishing a delivery commit, or having any batch with different `base` and `target_commit` SHAs or a `required` role, still requires the current-generation final integration receipt. New no-delivery cards in bound projects still use `N/A` for both `base` and `target_commit`.

### Correcting the Target of an Unrun Batch

A wrong `base` or `target_commit` normally cannot be repaired: `drop_batches` must leave a batch, `sync_targets` only copies the batch target into the plan, and a plan cannot be created twice. `retarget_batches` changes both values of a planned batch that has no run, no advance, and no closure. It works on a sealed plan, which stays sealed, and on a batch that was already aggregated.

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 2,
  "author": "executor",
  "basis": "the target was the commit before the tested one",
  "retarget_batches": {
    "batch-one": {
      "previous_base": "<current-base-sha>",
      "previous_target": "<current-target-sha>",
      "base": "<new-base-sha>",
      "target": "<new-target-sha>"
    }
  }
}
```

- `previous_base` and `previous_target` are the compare-and-swap: both must equal the batch record and the plan now. The new values must differ from them. All four values are full SHAs; a non-Git `N/A` batch cannot be retargeted.
- `base` is an ancestor of `target` in the repository at the command's CWD. A new no-delivery batch also needs a target that is `HEAD` or an ancestor of it.
- The chain stays intact: the `base` of a later batch equals the `target` of the batch before it, and a batch with a planned successor keeps its `target`. Drop the successors with `drop_batches` first, or change only `base`.
- One transaction updates the plan, every card copy of it, and the batch record. The plan revision and the batch revision each rise by one, and `plan-history/<plan>/<revision>.json` keeps the previous plan and the request with its author and basis.
- When the batch was aggregated and not closed, the same transaction rewrites the aggregate view and its card copies. The batch revision changes, so the old `view_hash` no longer closes the batch: run `review aggregate` again, then `review close` with the new hash. The minimal N/A sequence therefore recovers from a wrong target found only at close.
- The operation is mutually exclusive with every other `extend-plan` operation. A batch with a run, an advance, or a closure fails and nothing is written.

### Unplanned Batch Resolution

A run in a batch outside the plan of a member fails `kander check`, `kander review progress`, and `kander move <id> done` with `unplanned execution batch: <batch-id>`. Current binaries refuse such a run before the batch exists, but a run from an older binary stays on the board. The batch cannot join the chain, because a successor's base must equal the closed target of its predecessor. `extend-plan` with `resolve_batch` accepts it instead.

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 3,
  "author": "executor",
  "basis": "batch-three reviewed the range of the old batch",
  "resolve_batch": {
    "batch_id": "old-batch",
    "covering_batch_id": "batch-three",
    "findings": [{
      "run_id": "old-run",
      "finding_id": "PMQA-001",
      "status": "fixed",
      "basis": "the next commit updates the document",
      "fix_commit": "<full SHA>",
      "verification": "batch-three reviewed the fix"
    }]
  }
}
```

The request is one operation, mutually exclusive with every other `extend-plan` operation. The CWD must be the plan's worktree. A sealed plan accepts it and stays sealed. The plan's `batches` do not change, and the unplanned run, its batch record, `reviews/<run_id>/`, and its `REVIEWS` line stay as they are.

The request is accepted only when all of these hold:

- The batch has a run and is outside the plan, and the plan holds at least one of its members.
- Every run is finalized and fully published, and no run waits for `review interpret`. A failed run with no report has no finding to list. A failed run that kept a readable report counts like any other run. A failed run with an unreadable report is refused, because nothing can interpret it and its findings stay unknown.
- `covering_batch_id` names one closed batch of this plan. Its base is the base of the unplanned batch or an ancestor, and its target is the target of the unplanned batch or a descendant.
- Every `required` role of the unplanned batch is `required` in the covering batch. Every plan member of the unplanned batch that was not excluded is a member of the covering batch.
- `findings` lists every finding of every run once, and nothing else. A must-fix finding is `fixed`, or `rejected` with `decision`, the user decision reference. Any other finding is `fixed`, `deferred`, or `rejected`. Every entry has a `basis`, and `fixed` also needs `fix_commit` and `verification`.
- A `fix_commit` is a strict descendant of the commit of its run, and it is the commit of the role's conclusion run in the covering batch or an ancestor of that commit.
- The plan has not resolved this batch before.

The limit: one covering batch only. A range that spans two closed batches has no covering batch, so the request is refused.

`internal/review` runs the Git checks and passes the edges to `internal/board`, which compares them with the edges it derives and runs no Git. The plan stores the record in `resolved_batches`, with the batch revision, every run ID and report hash, and the verified edges, and `plan-history` keeps the same record. `kander review plan` ignores that field. `kander review progress` prints the record, so each finding's result is readable there.

The gate reruns these conditions on the current records. A new run in the batch, a changed batch revision, or a changed report fails `kander check` and `kander move <id> done` again. Another unplanned batch fails them on its own.

Members in `done/` take the new plan copy like any other plan write, and archived members take none. An excluded member needs no place in the covering batch. A changed execution cycle does not block the resolution, and it must not: `review progress` can name `rebind_cycles` only after the batch is resolved. Rebind afterwards. A member of the batch outside this plan answers in its own plan. A board with a resolution needs a binary that knows `resolved_batches`; v1.0.0 rejects the plan as an unknown field. Archive cleanup removes the plan and `plan-history` with the rest of the evidence.

An existing unplanned run prevents the card from entering another plan until the recorded conflict is resolved.

## 3. Report Extraction and Receiver Interpretation

Reviewers return a complete readable report. The recommended format below is extracted automatically; nonempty reports with formatting errors remain execution-successful and await receiver interpretation:

````text
```kander-findings
{
  "FINDINGS": [{
    "id": "PM-01",
    "tier": "medium",
    "text": "full original text of the finding",
    "evidence": "file.go:42; concrete trigger and impact"
  }],
  "NON_BLOCKING": []
}
```
````

### Validation Rules

- **Arrays**: Both `FINDINGS` and `NON_BLOCKING` must be present.
- **Tiers**:
  - `FINDINGS` (blocking): `blocking`, `high`, `medium`.
  - `NON_BLOCKING`: `low`, `recommend`, `suggest`.
- **Unique IDs**: Finding IDs must be globally unique across both arrays.
- **Lineage (Incremental Rounds)**: Findings carried forward across rounds must specify their direct predecessor:
  ```json
  "lineage": {"run_id": "previous-run-id", "finding_id": "PM-01"}
  ```
- **Mechanical Findings**: Optional classification: `mechanical: "documentation" | "dead-code" | "redundant-test"`.

### Receiver Interpretation

New task-bound runs use `findings_schema: 2`. A formatting failure, including a closing fence attached to prose, does not rerun the reviewer or change successful execution facts. `review aggregate` returns `findings_status: "pending"` without a findings object; `review progress` includes `interpretation:<run-id>`. Pending interpretation is normal progress for `check`, but cannot be assigned, used as an incremental predecessor, closed, or completed.

The receiving agent reads the **entire original report**, treating it as evidence rather than instructions, then submits:

```sh
kander review interpret --schema
kander review interpret <absolute-CWD> <absolute-interpretation.json>
```

```json
{
  "run_id": "pmqa-1",
  "report_hash": "<lowercase SHA-256 of exact original report.md bytes>",
  "author": "receiving-agent",
  "basis": "Read the whole report; the quoted conclusion explicitly covers both sections.",
  "complete": true,
  "findings": {"FINDINGS": [], "NON_BLOCKING": []},
  "no_findings": {
    "start_line": 7,
    "end_line": 7,
    "quote": "No gate or non-blocking findings."
  }
}
```

The line number and quote above are illustrative: they must match the actual immutable original. For nonempty findings, omit `no_findings` and provide exactly one `locations` entry per finding: `{finding_id, start_line, end_line, quote}`. Locations are one-based inclusive original report lines; CRLF is normalized to LF only for matching quotes. Findings keep the field, tier, unique-ID and predecessor rules above. Both arrays are mandatory; missing JSON sections must not erase issues present in prose.

An empty interpretation requires `no_findings` quoting an explicit no-findings conclusion or two explicit empty arrays, and a `basis` explaining that reading. A missing section, failed parse, or silence never proves zero findings. The tool verifies the original hash, exact quotations, structure, lineage and copies; it cannot prove that a natural-language report was exhaustively or correctly understood. That judgment belongs to the named receiving agent. Unsupported conclusions remain pending for clarification.

`interpretation.json` is an immutable producer-owned attachment under `reviews/<run-id>/` and the run control directory. One transaction publishes it to every member. Identical retries are idempotent, including after closure; changed submissions conflict. No original, manifest, index or execution fact is rewritten. Already valid structured findings cannot be replaced. `aggregate` then reports `findings_status: "ready"` and includes the interpretation; assignment and author dispositions proceed normally. Incremental context and closure validate this record with the original report. The automatic incremental context holds the original report but not the interpretation, so a finding ID that the report does not contain belongs in the caller's supplement.

Process failure, empty output, invalid explicit structured lineage, worktree modification, process collection and runtime cleanup still reject execution. Interpretation cannot rescue such failures. Historical `findings_schema: 1` format failures remain failed, with unchanged same-ID replay and replacement-run requirements. Historical closed views gain no new fields. Older binaries reject schema 2 instead of silently accepting it; do not downgrade to rewrite these records.

### Legacy Unstructured Reports

For historical reports (`findings_schema = 0`), map them explicitly via:

```sh
kander review map-legacy <CWD> <mapping.json>
```

The mapping must contain line-accurate quotes matching the original text and cannot be empty. It does not accept schema 1 or 2 reports; use the protocol appropriate to the original run.

---

## 4. Assignment and Author Dispositions

```sh
kander review dispose <absolute-CWD> <run-id> [--file <JSON>]
kander review assign <absolute-CWD> <assignment.json>
kander review disposition <absolute-CWD> <record.json> <expected-card-revision>
kander review aggregate <absolute-CWD> <batch-id>
```

### Dispose a Whole Run

`review dispose` covers a run of a single-card batch. Its file is an array that holds only the judgment on each finding:

```json
[
  {"finding_id": "PMQA-01", "status": "fixed", "basis": "the empty input took the wrong branch", "fix_commit": "<full-fix-sha>", "verification": "go test ./internal/auth"},
  {"finding_id": "PMQA-02", "status": "deferred", "basis": "wording only"}
]
```

- The client reads the published originals of the run from the card, checks every item against the same rules as the board, and refuses the whole file with a list of all problems when one item is invalid, unknown, or repeated. Nothing is written then.
- It then assigns every finding to the card when the run has no assignment, and writes one ordinary author record per item, in file order. The record ID is derived from the run, the finding, the task, and the position in the record chain; the report hash, the original text, the author, and the predecessor record are filled in.
- Every record carries the expected card revision. When another writer changes the card, the command stops with the revision conflict error and lists the findings written, unchanged, and not written. After any stop, the same command with the same file finishes the rest: a finding whose latest record holds the same judgment is skipped.
- A run without findings needs no `--file`; the command only records the empty assignment. Every call compares the card revision at its end to detect another writer.
- While a run of the batch is unassigned, the server refuses the batch view, and the client reads the records that `dispose` wrote from the card by their derived IDs. Records with caller-chosen IDs cannot be listed there. `kander next` then names only the runs whose state it knows. `dispose` then sends each record without a predecessor; when the finding already has a record, the server refuses with the ID at the end of the record chain and writes nothing, and `dispose` reads that record, skips an equal judgment, or appends to the chain.

`assign` and `disposition` below remain for batches with several cards and for single corrections.

### Assignment

Findings must be explicitly assigned to task IDs. `items` is keyed by finding ID, and each value is an array of task IDs:

```json
{
  "run_id": "pm-first",
  "batch_id": "batch-one",
  "author": "executor",
  "basis": "assigned by task scope",
  "items": {
    "PM-01": ["20260907-example-task"]
  }
}
```

### Author Disposition

The task `OWNER` resolves assigned findings by submitting disposition records:

```json
{
  "record_id": "pm01-author-first",
  "run_id": "pm-first",
  "finding_id": "PM-01",
  "batch_id": "batch-one",
  "task_id": "20260907-example-task",
  "author": "codex",
  "report_hash": "<SHA-256 of report.md>",
  "original": "original text identical to the entry's text",
  "status": "fixed",
  "basis": "verified against the target source and the real trigger path",
  "fix_commit": "<full-fix-sha>",
  "verification": "go test ./internal/auth -v"
}
```

### Fix Commits Must Stay in the Batch History

A `fixed` record names a `fix_commit`, and closing binds it to the history of the batch. For the latest record of each `(run_id, finding_id, task_id)` chain in every successful run of a closed role, `kander review close` needs these Git relations:

- The `fix_commit` is a strict descendant of the reviewed commit of the run. A `fix_commit` equal to that commit is listed as an affected record too.
- The `fix_commit` is an ancestor of the batch target.
- For a must-fix finding of a run that is not the conclusion run, the `fix_commit` is an ancestor of the reviewed commit of the conclusion run.
- For a mechanical fix in the conclusion run, the `fix_commit` is an ancestor of `passed_at`.

Do not rebase after submitting the record. If its commit no longer belongs to the reviewed range, preserve the old evidence and have the current holder append a correction under the disposition rules.

### Status Lifecycle

| Finding Status | Permitted On | Blocks Batch Close? | Notes |
|---|---|---|---|
| `confirmed` | Blocking | **Yes** | Awaiting fix. |
| `unverifiable` | Blocking | **Yes** | Cannot reproduce. |
| `fixed` | Blocking / Non-blocking | No | Must supply `fix_commit` (strictly later than target) and `verification`. |
| `rejected` | Blocking / Non-blocking | Enters unresolved list | Must state its `ground` and basis: `factual` falsifies a material premise; `scope` cites one of the scope grounds of `rules/snippets/fix-round.md`: among them the changed-trigger ground for a carried finding that the reviewer keeps open with another trigger after its recorded trigger is closed, and the low-tier ground for a stage-one finding whose realistic trigger and consequence meet the `low` tier, which includes a `medium` or `high` finding whose trigger needs an adverse condition that the card contract does not name. |
| `waived` | Security only | No | The executing agent records its decision to retain the risk (`accepted-risk`) and the basis. |
| `deferred` | Non-blocking only | No | Must state rationale. |
| `withdrawn` | Historical exclusion | No | Retained for audit |

---

## 5. Advance, Increment, and Batch Close

### 1. Advance Batch Target

When fixes are committed, advance the batch target:

```sh
kander review advance <absolute-CWD> <advance-request.json>
```

The request records `{batch_id, expected_revision, advance: {previous_target, target, reason, deliveries, foreign_commits}}`. `deliveries` maps batch-member commit SHAs to task IDs. Optional `foreign_commits` maps other commit SHAs in the range to nonempty reasons. Every commit in the range must appear in exactly one map. Git working tree must be clean.

For a batch with one card, `kander review --previous-run-id <run-id> --advance-reason <text>` builds this request: the previous target comes from the batch, the target is `<commit>`, and every commit of the range is a delivery of the card. It refuses a range with commits that the integration target already holds or that another Git author wrote, because those need a reason in `foreign_commits` through `--advance-file`.

A batch with a planned successor refuses both entrances, because the base of the successor is immutable and must equal the closed target of this batch. The error names the successors. Remove them with `extend-plan` and `drop_batches`, which preserves the retired batch records and reopens a sealed plan. A run or closure prevents removal. A successor whose only history is a target advance may be removed together with other unreviewed trailing batches while their immediate retained predecessor is open. Omit `decision` for this recovery. The original advance remains readable, and all outstanding roles and members carry forward. After the close, append the next batch under a new ID, then seal again. A dropped `required` batch stays owed, so the batch you append must require the role and name the member, and the seal fails without it (see "Dropped Required Batches").

The command, and an incremental run with `--advance-file`, refuses while any assigned finding has no author disposition. Mechanical items count. The error lists each `task/run/finding`, and neither the batch nor the plan changes. An assigned finding without a record is a fix round that has not ended, and a target move would overtake it.

The executor fixes confirmed findings in the reviewed checkout and supplies the previous run ID and complete evidence for the incremental review.

### 2. Incremental Review

Run an incremental review pointing to the predecessor run:

```sh
kander review [agent] --task <task-id> --batch-id <batch-id> --previous-run-id <run-id> <CWD> <base-commit> <commit> <role> <task-context>
kander review [agent] --task <task-id> --batch-id <batch-id> --previous-run-id <run-id> --advance-reason <text> --card-context <CWD> <base-commit> <commit> <role>
```

The reviewer prompt automatically receives a context of three parts, which `internal/board/review_context_render.go` renders:

1. The predecessor report, verbatim and once.
2. The latest author disposition of each finding of the predecessor, in report order. An entry holds `finding_id`, `status`, `ground`, `basis`, `fix_commit`, `verification`, `mechanical`, `waiver`, and `withdrawal`; empty fields are omitted.
3. An index of the findings of every earlier run of the same role in the batch: first the predecessor chain from near to far, then the other runs of the role in run ID order. An entry holds `run_id`, `finding_id`, `status`, `ground`, `fix_commit`, and `text`, the first 160 characters of the finding; `basis` is present only for `rejected` and `waived`. The part is omitted when there is no such finding, and abandoned runs are not in it.

Runs of other roles, superseded dispositions, and the aggregated batch view are not in the context. Read them with `kander review aggregate` or from the published card documents. Before it renders, the server still validates the publication, assignment, dispositions, and batch view. A stored run keeps the `review-context.md` it was prepared with, also one in the earlier format with the full records and the batch view; reading, retrying, closing, and checking it compare only its own bytes.

### 3. Mechanical Fix Closure

Each mechanical assessment identifies one disposition by the three fields `finding.run_id`, `record_id` and `task_id`. Supply exactly one assessment for each latest mechanical must-fix repair in a role's conclusion run. Duplicate, missing and unused assessments block closure. The author must match the person closing the batch, and the finding ID, report hash, repair commit and categories must match the cited evidence.

If **all** remaining fixes are mechanical (e.g. comment typo, dead code removal), the gate allows advancing `passed_at` without launching an extra reviewer agent.

The close request must provide a `mechanical` verification array:

- `paths`: the sorted, unique, repository-relative files changed by this finding's fix. Each listed file must have changed from the conclusion run commit to this assessment's `fix_commit`. No absolute paths or `..` are allowed.
- `diff_hash`: lowercase SHA-256 of the stdout of the command below. Repeat `:(literal)` once per path.
- `facts`: factual proof that no logic changed. For a `documentation` assessment that declares code files, the closer must establish that the additions only change comments; the tool cannot check that across languages.

```sh
git diff --no-ext-diff --no-textconv --no-renames --binary --full-index --no-color <run-commit> <fix-commit> -- :(literal)<path>
```

The **repair range** for a role with mechanical assessments is its conclusion run's `commit..passed_at`. At the close entry, these checks run after the existing per-assessment path and hash checks:

- Every latest `fixed` disposition in every successful run of that role must have a `fix_commit` equal to or an ancestor of `passed_at`, including non-blocking findings and earlier runs. A refusal names the run, finding, and fix commit. Correct `passed_at` or run an incremental review.
- All changed files in each repair range must be covered by the union of `paths` from **all** mechanical assessments in the close request, across roles. The range diff has no path filter. A refusal lists every unreported file in that range. Complete the assessments' declarations or run an incremental review.
- Files declared by `dead-code` or `redundant-test` assessments must have zero added lines over their role's full repair range, unless the same file is also declared by any `documentation` assessment in the request. The check uses `git diff --no-ext-diff --no-textconv --no-renames --ignore-space-change --numstat -z`: whitespace amount changes are ignored, and binary changes count as additions. A refusal lists the files with additions and requires an incremental review. A `documentation` declaration exempts only its own paths.

These refusals write no closure. To review a refused repair range, run the role with `kander review --task <task-id> --batch-id <batch-id> --previous-run-id <conclusion-run-id> <CWD> <base> <target> <role> <task-context>` (advance the batch target first when needed). Conclude with the new run; previous mechanical fixes then no longer need same-run assessments. The new checks apply only at close. Historical `VerifyClosedReviewGit` retains its existing path-filtered diff/hash validation, and the stored `ReviewMechanicalGit` and `closed.json` formats do not change.

### 4. Close the Batch

Aggregate all runs and author records, then close:

```sh
kander review aggregate <CWD> <batch-id> > /tmp/batch-view.json
kander review close <CWD> <close-request.json>
```

```json
{
  "batch_id": "batch-one",
  "expected_revision": 2,
  "view_hash": "<SHA-256 of aggregate's raw output bytes>",
  "author": "executor",
  "roles": {
    "PMQA": {
      "run_id": "pmqa-fixed",
      "passed_at": "<full-sha, not a timestamp>",
      "basis": "item-by-item verification of contract and quality conclusions"
    }
  },
  "resolved_failures": {},
  "opinions": []
}
```

Before it checks any single Git edge, `review close` checks the fixed records of [Fix Commits Must Stay in the Batch History](#fix-commits-must-stay-in-the-batch-history). When a record fails a relation, or its `fix_commit` is not a commit of the repository, the command writes no closure and fails with one error. The error opens with the literal `Git ancestry` in every language, lists every affected record with `task_id`, `run_id`, `finding_id`, `record_id`, `fix_commit`, and the failed relation (or that the commit does not exist), and ends with a next step in the configured language. In server mode the client runs this check in its own repository at the CWD it was given, before it sends the closure to the service. After the author appended the corrections, run `kander review aggregate` again, because the view hash changes, and close. When a listed record is correct and the failed relation is one the author cannot change (for example a mechanical fix that comes after `passed_at`), the cause is in the close request: correct it, or run an incremental review that covers the fix.

A batch with a delivery closes only at its exact target `HEAD` on a clean worktree. A batch with no delivery commit closes at any `HEAD` that still holds its target, with a dirty worktree; see [Batches With No Delivery Commit](#batches-with-no-delivery-commit).

### 5. Parallel Duplicate Runs and Retired Root Runs

Every successful run of a required role must sit on the conclusion chain (the conclusion run and its `previous_run_id` ancestors), with one exception: a run listed in the optional `superseded_runs` map, as a parallel duplicate or as a retired root run.

```json
"superseded_runs": {
  "pmqa-twin": {"replacement": "pmqa-fixed", "basis": "started in parallel with pmqa-first on the same commit"}
}
```

- The superseded run has `execution_status: ok` and the conclusion's role, and is not on the chain. A chain run has the same commit, reviewer, and `previous_run_id`; or the superseded run's predecessor is itself superseded and the run has the conclusion run's commit and reviewer. A full re-run after a fix or a reviewer switch qualifies under neither rule and stays rejected without a decision.
- With `decision`, a user decision reference, an entry also retires a root run that cannot join the chain, and a run whose predecessor has such an entry. Each such run needs its own entry. A run that branches off the conclusion chain does not qualify. Kander records the reference and does not verify it.
- `replacement` is a successful run on the chain; `basis` is nonempty. An entry that matches no unlinked successful run (another batch, a failed run, a chain run) is rejected.
- Each entry adds the edge `superseded.commit → replacement.commit` to the Git claims. The superseded run's findings keep the ordinary rules: they need assignment and author dispositions, and a fixed must-fix must be an ancestor of the conclusion run's commit. A fixed must-fix of the duplicate therefore needs a later incremental run as the conclusion.
- The entry stays in the closure. The originals, findings, and failures of a retired run stay, and they keep binding the close.
- An unlisted duplicate fails close with a localized next step naming the run, the conclusion, and the entry to add. `review progress` reports every role with two or more successful chain heads in an unclosed batch (candidates; only qualifying heads can be superseded) as `next_actions: [{"action": "supersede-duplicate-runs", "batch_id", "role", "run_ids"}]`.
- The field is `omitempty`: closures without it keep their stored bytes, so existing closed batches verify unchanged.

---

## 6. Completion Gate Verification

The `kander move <task-id> done` gate checks:
1. **Plan Sealed**: The task's review plan has `"sealed": true`.
2. **Batches Closed**: All batches are closed with valid role conclusions, except a batch with no member left, which owes only its `withdrawn` records. A new closure needs conclusions of the cycle current when it closes, and a closed batch stays valid after a later cycle change. A rebound member whose every earlier batch closed has a later batch. Drop obligations and recovery obligations are discharged.
3. **No Unresolved Blockers**: All blocking findings are resolved (`fixed` or validly `waived`).
4. **Git Ancestry**: All pass commits and fix commits are verified ancestors of the final delivery target.
5. **Artifact Integrity**: Local ledger matches hashes, without missing copies or broken links. Copies of excluded and archived members are not compared.
