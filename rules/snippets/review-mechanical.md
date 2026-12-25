# Closing Mechanical Findings

Read this file when a confirmed must-fix finding is marked `mechanical`, or when you classify one as mechanical. It says which fixes close without a reviewer re-run, and how.

## Evidence and Scope

- Closing on mechanical evidence applies to gate findings in three categories. In the structured item, the reviewer sets `mechanical` to exactly `documentation`, `dead-code`, or `redundant-test`; `[mechanical]` in human-readable prose is only a display tag and is not the machine binding. They are assessed with the gate findings, fixed and committed, and closed by the main agent's mechanical evidence. For `documentation`, retain the sentence-by-sentence comment comparison. For `dead-code`, retain the reference search output; when the fix also deletes tests, list the existing retained locations of every coverage requirement the reviewer asked to preserve, with file and test names. If preserving that coverage requires adding or moving test code, the item cannot close on mechanical evidence alone and needs incremental re-review. For `redundant-test`, provide an assertion correspondence table: map every input, assertion, and error branch of each deleted test to its existing retained coverage, with file and test names. If any entry has no retained coverage, the item cannot close on mechanical evidence alone; preserve or move the unmatched assertions and include that repair in incremental re-review. A mechanical-only round is one whose confirmed must-fix items are all mechanical. Its repair range runs from that role's last reviewed commit to the commit on which the role passes (`passed_at` in the closure request). The round skips a reviewer re-run only when this range contains no changes other than mechanical fixes that qualify for closure on this evidence; the role passes at `passed_at` after mechanical verification. If the range contains any other changes, that role incrementally re-reviews the repair range. When mixed with non-mechanical items, incremental re-review covers the non-mechanical fixes and any other changes that do not qualify for mechanical closure, and states which mechanical items the caller closed. Follow `snippets/review-batches.md` "close" for the closure evidence and Git checks. When the reviewer omits the field, the main agent may independently classify the item per the definition and records the absent reviewer label; classifying non-mechanical defects as mechanical to skip re-review is forbidden.
- Mechanical-only fixes (and the `Security` self-review fixes of `snippets/self-review.md` "Order") use `review advance <CWD> <absolute-request.json>` to CAS the batch target without a reviewer, with batch ID, expected revision, and the advance-file contract covering every task delivery plus `foreign_commits` for outside commits, at a clean worktree. The closing main agent supplies a separate `mechanical` assessment per exception, bound to the exact run/finding/task/author record, report hash, fix SHA, reviewer category (including an absent label), verification facts, and changed paths with their Git diff hash. A disposition's mechanical label alone cannot advance PASSED_AT, and existing labels are not proof. Non-mechanical must-fix items require a subsequent review covering the fix commit.

## Mechanical Entries of a Close Request

A same-run must-fix needs `disposition.mechanical` or a later review run. When `mechanical` is set, `close` also needs one `mechanical` entry for that disposition: `record_id`, `finding.run_id`, `finding.finding_id`, `task_id`, `author`, `category`, `reported_category` (empty when the reviewer omitted it), `report_hash`, `fix_commit`, `basis`, `facts`, `paths`, and `diff_hash`. `paths` is the sorted unique repository-relative set of files changed by this finding's fix, with no absolute path and no `..`. Each declared file must have changed from the conclusion run commit to this assessment's `fix_commit`. `diff_hash` is the SHA-256 of the stdout of:

```sh
git diff --no-ext-diff --no-textconv --no-renames --binary --full-index --no-color <run-commit> <fix-commit> -- :(literal)<each path>
```

For each role with mechanical assessments, its repair range is the conclusion run's `commit..passed_at`. After the existing per-assessment path and hash checks, the close entry enforces all of the following:

- Every latest `fixed` disposition in every successful run of that role, including earlier runs and non-blocking findings, has a `fix_commit` equal to or an ancestor of `passed_at`. A refusal names the run, finding, and fix commit; correct `passed_at` or run an incremental review.
- The union of `paths` from all mechanical assessments in the request, across roles, covers every changed file in each repair range. The range diff has no path filter. A refusal lists every unreported file in that range; complete the declarations or run an incremental review.
- Each path declared by a `dead-code` or `redundant-test` assessment has zero added lines over that role's whole repair range, unless any `documentation` assessment in the request also declares that path. The check uses `git diff --no-ext-diff --no-textconv --no-renames --ignore-space-change --numstat -z`: changes only to whitespace amount are ignored, and binary changes count as additions. A refusal lists the files with additions and requires incremental review. Documentation declarations exempt only their own paths; for code files, the closer must establish in `facts` that additions change comments only.

These refusals write no closure. Run an incremental review of the refused repair range using `kander review --task <task-id> --batch-id <batch-id> --previous-run-id <conclusion-run-id> <CWD> <base> <target> <role> <task-context>` (advance the target first when needed), then conclude with the new run. Earlier mechanical fixes no longer need same-run assessments. These checks apply only at close; historical `VerifyClosedReviewGit` keeps the existing per-assessment path-filtered diff/hash checks. The `ReviewMechanicalGit` and `closed.json` formats are unchanged.

```json
{
  "batch_id": "batch-one",
  "expected_revision": 3,
  "view_hash": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
  "roles": {
    "PMQA": {
      "run_id": "pmqa-1",
      "passed_at": "89abcdef0123456789abcdef0123456789abcdef",
      "basis": "the mechanical documentation fix matches the finding"
    }
  },
  "resolved_failures": {},
  "opinions": [],
  "mechanical": [{
    "record_id": "pmqa-01-author",
    "finding": {"run_id": "pmqa-1", "finding_id": "PMQA-01"},
    "task_id": "20260907-example-task",
    "category": "documentation",
    "reported_category": "documentation",
    "report_hash": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
    "fix_commit": "89abcdef0123456789abcdef0123456789abcdef",
    "basis": "comment text only",
    "facts": "the diff contains no code change",
    "paths": ["docs/example.md"],
    "diff_hash": "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
  }]
}
```
