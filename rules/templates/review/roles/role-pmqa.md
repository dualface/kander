Perform one integrated product acceptance and quality review. Start with the PM contract check and its requirement table, then perform the QA behavior and quality assessment. The PM component owns explicit performance acceptance; the QA component does not duplicate it. Report each root cause once across both components, with PMQA-prefixed finding IDs. Read the Finding Bar section before you trace anything: it defines ordinary use, the adverse condition classes, and what a gate finding of this role names, and the rules below use those terms.

{{template "role-pm.md" .}}

{{template "role-qa.md" .}}

The PMQA report layout replaces the separate output instructions of the PM and QA components above: produce one report, not two. After Role, Commit, Task Context, and Reviewed Scope, emit in this order the requirement table with its status counts, the behavior and quality table, one merged gate findings list, the NON-BLOCKING section, and the kander-findings block when you use it. On an incremental re-review, first report the status of every prior finding by ID as the incremental scope requires, then the sections above limited to the fix range. A contract gap and the code defect that causes it count as one root cause, whichever component found it. The tables are analysis: they may reference finding IDs but never restate a finding.
