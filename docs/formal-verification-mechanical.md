# Mechanical review exceptions

[ReviewMechanical](../formal/KanderFormal/Machines/ReviewMechanical.lean) decides
seven guards used by [the board](../internal/board/review_mechanical.go).
[The proofs](../formal/KanderFormal/Proofs/ReviewMechanical.lean) cover all
Boolean inputs and show that the final evidence check preserves the ordered
sequence of claims, including multiplicity. The generator enumerates 120
inputs at depth one. Each guard is independent of earlier machine state.

The board indexes assessments by the tuple of run, record and task. It checks
uniqueness before insertion and removes a key only after checking attribution,
classification, the report and fix, the independent basis and facts, and the
scope. Missing keys and leftovers reject the exception. A digest has 64 lowercase
hexadecimal digits. The scope is a nonempty sorted list of distinct clean
repository-relative paths. Documentation fixes may add lines.

The host supplies the selected runs, latest dispositions, string and path
comparisons and verified Git data. The kernel checks admission given those
facts. The closing agent remains responsible for the assessment itself.
