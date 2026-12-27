# Measuring executor tokens across rule versions

Run these commands at the root of the Kander repository with Python 3.10 or later.
The first needs a working project binding, Git tags and delivery objects, and the
executor logs on this machine. The tests use only synthetic data.

```sh
python3 -IB scripts/execution-tokens/measure.py
python3 -IB -m unittest discover -s scripts/execution-tokens
```

The script calls `kander list done --json`, `kander show --brief` and
`kander show --document reviews/plan.json` with JSON output. It reads the
matching local logs and Git history. It prints aggregate JSON to stdout.
It never starts an agent or writes a board, session dump or per-card export.
Use the same checkout history and local data retention when comparing runs.
Missing tags, Git objects or failed Kander commands stop a run.

## Selection

- The default window covers cards started and completed from December 15
  through December 26, 2026, inclusive, on the project's UTC+8 clock.
  `--until YYYY-MM-DD` changes the exclusive upper bound on both dates.
  Only completed cards still in `done` are visible. Archival can change a rerun.
- Skip group and shared flows. The two supported executor names are `codex`
  and `agyc`. Other aliases and log formats stay outside the comparison.
  Require one generation, matching claim and delivery, and a unique session
  from the card header. Read only the session named there. Codex needs
  one uncompressed rollout under the local Codex home. The other adapter
  uses the local Antigravity CLI transcript for that session.
- Check the Codex session ID and Git branch or the task branch in an
  Antigravity tool result. Reject records outside the card's lifetime with
  one minute of tolerance before start for timestamp rounding and five
  minutes after finish for the executor's final checks and reply.
- Identify the rules from tool results in the first 20 responses. Require
  both the installed entry's entire **Every Session** body and the
  corresponding execution guide heading. `families` reports the reference
  tags for those fingerprints. `old.18`, `old.19` and `old.31` use
  v2.0.0-beta.18, .19 and .31. `new.32` uses v2.0.0-beta.32, the first
  release containing both `cc5b5619` and `3f492b53`. Several releases can
  share a fingerprint. This identifies the active loading procedure.
  The precise binary version and separate effects of the two changes
  remain unknown. Multiple entry fingerprints, conflicting phases or
  missing evidence exclude a card.

## Counting

For Codex, deduplicate cumulative `token_count` snapshots and check each
increase against `last_token_usage`. Independently reconcile unique
`token_usage_record` response IDs with the thread counter across turns.
A replay contributes zero. A new response with a new ID counts even if
its usage equals an earlier response. Require the two sequences to agree,
allowing the snapshot sequence to omit the responses immediately preceding
`compacted` markers. Count the verified thread total once. Cached reads
already belong to input. Reasoning already belongs to output.

For `agyc`, count each completed `PLANNER_RESPONSE` and `CHECKPOINT` once by
step index. In this transcript format `input_tokens` and `cache_read_tokens`
are separate. The diagnostic `cache_exceeds_input` counts calls where the
second value alone exceeds the first. Include both in input, then add
`output_tokens` once. Recheck this convention if the log format changes.

Both adapters reject gaps they can detect, conflicting replays, incomplete
turns, missing counts and mixed models. A completed terminal event cannot
prove the provider logged every request. Retries with recorded usage in
the executor session count. Separate reviewers, child sessions, pre-launch
work and retries with no recorded usage are outside this metric.

## Reading the output

- `excluded_before_grouping` counts each exclusion once at the first failed
  check. Unknown phase, attribution or usage is never assigned by date.
  `windows` shows accepted start dates. `descriptive_only` pools workloads
  for coverage checks.
- `groups` holds counts, exclusions after grouping, input including hits,
  cached hits, output, call counts and per-card total ranges and medians.
  The key fixes agent, model, effort (`-` when encoded in the model),
  a single sealed external PMQA batch with Security N/A, task type,
  scale, difficulty and a power-of-two band of added plus deleted lines.
  Git measures the first review base through the delivery commit. Binary
  and empty diffs are excluded. Generated files and merged upstream
  changes can distort this proxy for work.
- Each card has equal weight. Change is 100 times the difference in medians
  divided by the old median. `halved` uses the unrounded values. A missing
  side or zero baseline produces a reason without a change or verdict.
  Calls include compactions. `compact_tokens` is already in the total.
  `inputs_per_call` divides all input in the group by its recorded calls.
- Extend the end date after more ordinary work completes. Only compare
  matching groups with evidence for both phases. A change to self-review,
  model or executor can leave no overlap. Keep those gaps visible.
  Small samples describe the observed cards and cannot isolate causality
  or determine billing.
