# Review Plans, Dispositions, and Batch Closure

Read `## plan` before creating a standalone card's first review plan; read the full file for a task group, or when `kander next` or a manual `extend-plan`/`close`/`advance` step names it. When no role runs, read only `snippets/review-not-applicable.md`.

## Controlled Plans, Author Dispositions, and Batch Closure

- Before completing an active card, establish a machine-readable execution review plan with `kander review plan <CWD> <absolute-plan.json>`. The plan names the cycle, author and basis, worktree, language, members, ordered batch IDs, each batch base/target, and every role requirement in the exact two-key set (`required` or `N/A: <reason and applicable rule basis>`, resolved through the existing precedence). Inapplicable review needs explicit N/A records; empty indexes never imply exemption. Completed historical cards may remain `legacy-untracked` without an invented PASS.
- A single known batch may use a sealed plan. For incremental scheduling:
  - Create the plan unsealed once the members that are ready for review are in `working/` or `review/` and before the first batch runs; it need not wait for the last member of the group.
  - Append each later batch with `review extend-plan <CWD> <absolute-request.json>` and the expected plan revision, after its predecessor closes and before its first run.
  - A group member that starts after the plan exists joins the plan with `add_members` before the seal, and then takes a batch like any plan member. The operation changes the plan members only, never the group's members, and it does not lift the anchor rule of `KANDER-TASK-GROUP-RULES.md`.
  - `extend-plan` never removes a member, and a member already in `done/` or `archived/` cannot be extended.
  - Seal only after every member that is not excluded (it has no member exclusion record, `snippets/commands/move.md`) is assigned and every dropped `required` batch has a planned replacement that names the same members and requires the same roles.
  - Unsealed plans and unclosed batches block done; never replace a plan to discard failed runs or reset the same cycle.
  - Reclaim-induced cycle changes are rebound per `snippets/review-recovery.md` "Runs of an Old Execution Cycle", and a run of the old cycle in an open batch no longer closes it: run the role again in the new cycle.
  - Advance and extend-plan run against the plan's worktree; their CWD must name the same directory as the plan's `cwd`.
- CWD equivalence: every evidence command resolves its CWD argument once, the way `kander review` resolves the worktree root (symlinks resolved, absolute, cleaned), and uses that form for Git checks and stored evidence. Stored and supplied CWDs then compare lexically: a trailing separator and repeated or `.` segments are ignored, and on Windows `\` and `/` are interchangeable and case is ignored, so `C:\x\wt`, `c:/x/wt/`, and `C:/x/wt` are one directory. POSIX comparison stays case-sensitive. A different directory is still rejected; no filesystem identity is compared, so a junction or symlink spelling that the resolution does not remove stays a different directory. Stored plans and closures are never rewritten.
- Reviewers return a complete readable report and preferably one `kander-findings` fenced JSON object for automatic extraction. The normalized result has mandatory `FINDINGS` and `NON_BLOCKING` arrays; every item has `id`, `tier`, `text`, and `evidence`, with unique IDs across both arrays, gate tiers only in FINDINGS and the rest only in NON_BLOCKING. A mechanical gate item may contain `mechanical` as `documentation`, `dead-code`, or `redundant-test`. The finding identity is `(run_id, finding_id)`; incremental carried items use explicit `lineage: {run_id, finding_id}` pointing to an actual item in the immediate predecessor.
- Attribute every item through `review assign <CWD> <absolute-assignment.json>` with run/batch, the assigning author and basis, and explicit item-to-task arrays; cross-card findings name every actual owner. An empty assignment is valid only for a parsed report with no items.
- Each executing agent verifies and submits only its own assigned findings through `review disposition <CWD> <absolute-record.json> <expected-card-revision>` while working, binding record/run/finding/batch/task IDs, author, original report hash and item text, status, factual basis, and the applicable fix SHA and verification. Revisions append a new record referencing the previous one. A successor OWNER may append an independently verified conclusion on the same task; former owners cannot submit after handoff, and the orchestrator never impersonates an author or overwrites records.
- Must-fix statuses are confirmed/fixed/rejected/unverifiable/waived (`deferred` is invalid). Confirmed and unverifiable block closure; rejected needs factual evidence, the low-tier scope ground of `snippets/fix-round.md` "Main Agent Verification Duty", or the user's quoted decision and stays on the unresolved list; fixed binds a later fix commit and actual verification. Non-blocking statuses are fixed/deferred/rejected, each with a basis, required for every assigned non-blocking item. Delegated placeholders are invalid.
- For a Security gate finding (also historical CSA/Hacker), the executing agent may record `waived` with `waiver.policy` set to `accepted-risk`. Record the agent's decision in `waiver.decision` and the evidence, impact and rationale in `basis`. A retained risk stays on the unresolved list. A waiver applies only to the finding and grants no contract change or integration authority.
- `review aggregate <CWD> <batch-id>` validates all run publications and author originals and publishes a generated disposition view to every member, preserving author wording and attribution; members without findings need no notification merely to copy conclusions. The orchestrator may add separately attributed verification opinions to the closure request; they do not replace author dispositions.
- Finish every assigned fix round before moving a batch target: `review advance` and `--advance-file` refuse while any assigned finding, mechanical items included, has no author disposition, and the error lists each task, run, and finding. When a batch is already past a member's finding, send that member's fix with base set to the current batch target and the run reference on the advance chain (`snippets/commands/dispatch.md`).
- Incremental `review --task ... --previous-run-id ...` loads the previous report, author records, and generated batch view automatically; manual context is a verbatim supplement. The prior semantic conclusion may be FAIL. Missing, inconsistent, foreign-member, wrong-language, or wrong-round evidence rejects before launch; retries retain the frozen input and reject changed supplemental text. The task context of an incremental round is the frozen snapshot of the batch, never the live spec. When only the task context differs, the rejection names the batch and, when one exists, the absolute path of a published snapshot to pass instead; without one, start a new batch.
- Close a single-card batch after every required role has a single passing chain-head run through `kander review finish <CWD> <batch-id> [--basis <ROLE>=<text>]...`, which runs `aggregate` and `close` automatically. Use `kander review close <CWD> <absolute-request.json>` for task-group batches or when `review finish` refuses (failed runs, multiple chain heads, pending `review interpret`, mechanical fixes, off-chain runs, or opinions):
  - The close request binds batch ID, expected revision, the SHA-256 of the exact aggregate JSON output (with `--json`, the `view_hash` field of the printed object), selected role run IDs, PASSED_AT as a full commit SHA rather than a timestamp, and verification basis. It also links failed attempts to their successful replacements. Failed execution is never PASS, and one successful role cannot stand in for missing roles.
  - Closure of a batch with a delivery verifies the final clean HEAD; a batch with no delivery commit (base equals target, no role `required`) needs only a target that is `HEAD` or an ancestor of it (`snippets/review-not-applicable.md`).
  - Closure verifies the Git relationships among base, passing commits, fixes, and target, and publishes the final target with the complete disposition; partial publication is not closure.
  - A closed batch accepts no new runs, target advances, or author changes, and the next batch uses its final target as base.
- `check` and `move done` share structural validation: pending author conclusions are legitimate progress, malformed existing evidence is an error, and structural validation never asserts integration. Integration authorization, delivery checks, rebase handling, and final Git verification remain mandatory. For a non-Git workflow with every role explicitly N/A, base and target_commit may both be N/A and the closure records Git as inapplicable; required roles always need real commit targets.

## plan

Required: `schema` (`1`), `plan_id`, `author`, `basis`, `cwd` (the same directory as the command CWD per "CWD equivalence"; stored in its resolved form), `task_ids`, and `batches`. Each batch requires `batch_id`, `task_ids`, `base`, `target_commit`, and `requirements`. `requirements` has exactly `PMQA` and `Security`; each value is `required` or `N/A: ` plus a non-empty reason. The first batch omits `previous_batch_id`; each later batch sets it to the preceding `batch_id`. `report_language` is optional when every member card has `LANGUAGE`. `sealed` is optional and means every member appears in a batch; for a standalone card with a required role, omit `sealed` or set `"sealed": false` and seal after the last batch closes. `base` and `target_commit` may be `N/A` only when every role is `N/A`. Unknown fields are rejected; IDs match `[a-z0-9][a-z0-9-]{0,63}`; commits are 40 or 64 lowercase hex characters (run `kander review plan --schema` for the full schema).

```json
{
  "schema": 1,
  "sealed": false,
  "plan_id": "implementation-cycle",
  "author": "codex",
  "basis": "confirmed task and this repository's AGENTS.md",
  "cwd": "/absolute/worktree",
  "report_language": "en",
  "task_ids": ["20260907-example-task"],
  "batches": [{
    "batch_id": "batch-one",
    "task_ids": ["20260907-example-task"],
    "base": "0123456789abcdef0123456789abcdef01234567",
    "target_commit": "0123456789abcdef0123456789abcdef01234567",
    "requirements": {
      "PMQA": "required",
      "Security": "N/A: security-role exception in this repository's AGENTS.md"
    }
  }]
}
```

## Evidence Command JSON

`kander review <plan|extend-plan|assign|disposition|interpret|map-legacy|advance|close|abandon> --schema` prints every accepted JSON field of that command, including nested fields, whether it is required, its type, closed values, and a description in the interface language. It takes no CWD and no JSON file, does not locate a board, and writes nothing. Field names in that output stay English. `kander review --schema` covers the JSON files of a normal review run. `aggregate`, `progress`, `publication`, `confirm`, `finish`, and `skip` have no schema output.

The decoder rejects unknown fields. An ID starts with a lowercase letter or digit and then contains at most 63 more characters from `[a-z0-9-]`. A commit is 40 or 64 lowercase hex characters, never a timestamp. `cycles`, `owners`, `recorded_at`, `revision`, and `submitted_revision` may be sent and are replaced by the command.

### extend-plan

Required: `plan_id`, `expected_revision`, `author`, and `basis`. Send exactly one of the operations below; only `batch` and `seal` may travel together.

- `batch` needs `batch_id`, `previous_batch_id` equal to the plan's current last batch, `task_ids`, `base`, `target_commit`, and `requirements`. It does not accept `cwd` or `report_language`; those belong on `plan`. Every member of a new batch must be in `working/` or `review/`; other plan members may be terminal. A sealed plan takes a `batch` only when one of its members is a rebound member whose new cycle has no batch (`snippets/review-recovery.md` "Runs of an Old Execution Cycle").
- `seal` is refused while a drop obligation has no later batch that requires the role and names the member.
- `add_members` lists task IDs of started cards of the plan's group and works only on a plan that is not sealed:
  - Every listed card must be in `working/` or `review/`, carry the plan's `TASK_GROUP` (a plan whose members share none takes none), belong to no plan, have no member exclusion and no run in a batch outside the plan, and report in the plan's `report_language`.
  - The request is refused as a whole, writing nothing, when one card fails; the error names the card and the condition. An empty list or an invalid task ID is refused too.
  - The new members become plan members with their current execution cycle and a plan copy. They own no batch until a `batch` names them, and the seal waits for that until the member is excluded (it has a member exclusion record, `snippets/commands/move.md`), which the seal skips.
  - The holder of every started new member confirms the same publication, as every started plan member does.
- `rebind_cycles` maps a task ID to the cycle digest from `review progress` and must name exactly the members whose cycle changed.
- `sync_targets` maps a batch ID to that batch's current target commit.
- `retarget_batches` maps a batch ID to `previous_base`, `previous_target`, `base`, and `target`. The previous values must equal the current ones, the batch must have no run, advance, or closure, the chain must stay continuous, and a batch with a planned successor keeps its target. It also works on a sealed plan and on an aggregated batch: aggregate again afterwards, because the old view hash no longer closes it.
- `drop_batches` lists trailing batches in plan order:
  - A run or closure prevents removal. An advance on the tail permits removal only while its immediate retained predecessor is open, the entire tail has no runs or closures, and the request omits `decision`. All required reviews then remain owed.
  - Removing the tail preserves the original batch records and advance history, retires its IDs, and reopens a sealed plan.
  - For a tail without an advance, a dropped required review stays owed unless the request carries the user's `decision`.
- `release_obligation` has `kind` (`dropped` or `recovery`) and `task_ids`, needs `decision`, and also works on a sealed plan.
- `resolve_batch` accepts an unplanned batch that already ran (`snippets/review-recovery.md` "Unplanned Batches").

`decision` is refused on any operation that does not name it above, except inside `resolve_batch`.

```json
{
  "plan_id": "implementation-cycle",
  "expected_revision": 1,
  "author": "coordinator",
  "basis": "previous batch is closed",
  "seal": true,
  "batch": {
    "batch_id": "batch-two",
    "previous_batch_id": "batch-one",
    "task_ids": ["20260907-example-task"],
    "base": "0123456789abcdef0123456789abcdef01234567",
    "target_commit": "89abcdef0123456789abcdef0123456789abcdef",
    "requirements": {
      "PMQA": "required",
      "Security": "N/A: security-role exception in this repository's AGENTS.md"
    }
  }
}
```

### assign

Required: `run_id`, `batch_id`, `author`, `basis`, and `items`. `items` maps each finding ID to an array of task IDs. The keys are finding IDs, not assignee names, and they must be exactly the findings in the report.

```json
{
  "run_id": "pmqa-1",
  "batch_id": "batch-one",
  "author": "coordinator",
  "basis": "assigned by task scope",
  "items": {"PMQA-01": ["20260907-example-task"]}
}
```

### disposition

Required: `record_id`, `run_id`, `finding_id`, `batch_id`, `task_id`, `author`, `report_hash`, `original`, `status`, and `basis`. `author` must be the assignment owner of `task_id` unless a successor owner appends a later record. `report_hash` is the lowercase SHA-256 of `report.md`. `original` is the finding text verbatim. `status` is one of `confirmed`, `fixed`, `rejected`, `unverifiable`, `waived`, or `deferred`. `fixed` also requires `fix_commit` (a later full commit) and non-empty `verification`. `fix_commit` and `mechanical` are forbidden for every other status. `verification` is required only when status is `fixed`; other statuses may include it and the command keeps the value. Optional `authorization` is sent only when the card has an active dispatch, and optional `previous_record_id` is set when this record replaces an earlier one. `mechanical` is allowed only on `fixed`, and only as `documentation`, `dead-code`, or `redundant-test`. `waived` requires `waiver` and is only for Security; other statuses forbid `waiver`.

```json
{
  "record_id": "pmqa-01-author",
  "run_id": "pmqa-1",
  "finding_id": "PMQA-01",
  "batch_id": "batch-one",
  "task_id": "20260907-example-task",
  "author": "codex",
  "report_hash": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
  "original": "original text identical to the finding text",
  "status": "fixed",
  "basis": "the cited path now matches the contract",
  "fix_commit": "89abcdef0123456789abcdef0123456789abcdef",
  "verification": "go test ./internal/review",
  "mechanical": "documentation"
}
```

### advance

Required: `batch_id`, `expected_revision`, and `advance`. `advance` requires `previous_target`, `target`, `reason`, and `deliveries`. `target` equals the clean worktree HEAD. `deliveries` maps a commit in `previous_target..target` to a member task ID. Optional `foreign_commits` maps every other commit in that exact range to a non-empty reason. Each commit appears in exactly one map. Attribute member commits to their owner. Record a clean reception merge in `foreign_commits` with both parent SHAs and its reception purpose.

```json
{
  "batch_id": "batch-one",
  "expected_revision": 2,
  "advance": {
    "previous_target": "0123456789abcdef0123456789abcdef01234567",
    "target": "89abcdef0123456789abcdef0123456789abcdef",
    "reason": "mechanical documentation fix",
    "deliveries": {
      "89abcdef0123456789abcdef0123456789abcdef": "20260907-example-task"
    }
  }
}
```

### close

Required: `batch_id`, `expected_revision`, `view_hash`, `author`, and `roles`. `view_hash` is the lowercase SHA-256 of the exact `review aggregate` output; when the command ran with `--json`, it is the `view_hash` field of the printed object. `roles` contains each required role and omits N/A roles. Each role needs `run_id`, `passed_at`, and `basis`. `passed_at` is the run commit, or the mechanical fix commit when every remaining must-fix fixed in that same run has a mechanical assessment. `resolved_failures` maps each failed run ID to its successful replacement; send `{}` when there is none. Optional `superseded_runs` maps a successful run outside the role's conclusion chain to `{"replacement": "<successful run on the chain>", "basis": "<why it is retired>"}`. Without `decision` it accepts only a parallel duplicate: a chain run has the same commit, reviewer, and predecessor, or the run's predecessor is itself superseded and the run has the conclusion's commit and reviewer. A run with another reviewer or a full re-run after a fix does not qualify. With `"decision": "<user decision reference>"` the entry also retires a root run, and a run whose predecessor has such an entry; Kander records the reference and does not verify it. Each entry adds the Git claim that the superseded run's commit is an ancestor of the replacement's commit. The superseded run's findings still need assignment and author dispositions; when one of its must-fix findings is fixed, first run an incremental review after the conclusion run and conclude with that run. `review progress` lists such duplicates as `next_actions` entries with `action` `supersede-duplicate-runs`, and the close error names the run, the conclusion, and the entry to add. Optional `opinions` are notes from the closer and do not replace author dispositions; omit them or send `[]`.

A mechanical fix closes with extra `mechanical` entries (`snippets/review-mechanical.md`). When `close` refuses with `Git ancestry`, see `snippets/review-recovery.md` "Git Ancestry Refusals".

```json
{
  "batch_id": "batch-one",
  "expected_revision": 3,
  "view_hash": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
  "author": "coordinator",
  "roles": {
    "PMQA": {
      "run_id": "pmqa-1",
      "passed_at": "89abcdef0123456789abcdef0123456789abcdef",
      "basis": "the incremental re-review of the fix reports no open finding"
    }
  },
  "resolved_failures": {},
  "opinions": []
}
```
