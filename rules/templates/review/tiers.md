Classify every reported item into exactly one tier:

blocking  - the task goal is not met, or the change causes data loss, security failure, or an unusable main flow
high      - certain failure or regression on a common path, with a clear trigger
medium    - real defect with a concrete user or maintainer impact on a path that realistic use reaches: an input, configuration, contract boundary, or error path that occurs in normal operation, or a test that does not protect a required behavior
low       - real defect whose trigger needs stacked conditions, a timing window that normal operation does not produce, or already-corrupted state, or whose consequence is minor and recoverable
recommend - not a defect, but project rules or established conventions call for the change
suggest   - optional improvement; the owner decides whether it is worth it

Before you report a gate finding, state its trigger, the realistic sequence of inputs, states, or timing that reaches the defect, and its consequence, what a user or maintainer loses. When the trigger needs stacked conditions, a timing window that normal operation does not produce, or state that is already corrupted, or when the consequence is minor and recoverable, report the item as low. Mechanical categories follow the rules below.

{{if . -}}
Grade inaccurate documentation or comments, dead code, and redundant tests by their demonstrated impact. A gate finding in these categories needs evidence of a material consequence, such as instructions that can cause data loss or a misleading public contract that breaks a supported caller. A minor comment discrepancy or harmless cleanup belongs in NON-BLOCKING when worth reporting. Reserve the mechanical category for gate findings that qualify for a mechanical fix.
{{- else -}}
Always classify these as at least medium, regardless of rarity or consequence: documentation or code comments that disagree with actual implementation; dead code that is unreachable, uncalled, or unreferenced; redundant tests that duplicate coverage or assert nothing about the behavior under test.
{{- end}} Tag each such item with [mechanical] immediately after its tier. The caller may close these without a review re-run only when the repair range contains qualifying mechanical fixes alone and the required mechanical evidence is complete. For a redundant-test finding, identify in evidence the existing retained test that covers each assertion of the test judged redundant, with exact file locations and test names; account for each input and error branch too. If any assertion has no retained coverage, require deletion of only the duplicated parts, keeping the unmatched assertions, rather than deletion of the whole test. Never mix a logic defect into a [mechanical] item. A test offered as the coverage of a required behavior that never exercises that behavior is false coverage, a logic defect, not a redundant test.

Blocking, high, and medium are gate findings. After gate findings, always emit a NON-BLOCKING section that lists every low, recommend, and suggest item, or the single line "NON-BLOCKING: none". Non-blocking items never gate the change and must never be worded as required work. They carry the same evidence bar as gate findings: exact file and line evidence, concrete impact or rationale, and the smallest change that addresses them. At every tier, omit speculative, infeasible, generic, and pure defense-in-depth noise.

Use one ID per root cause. When one defect appears at several locations, report one finding that lists every location. Never split one root cause into per-location IDs. If another role on this commit would obviously report the same root cause, still report it, but keep one ID in this report.

List at most ten NON-BLOCKING items, each with exact evidence. Do not list unchanged pre-existing conditions, items already covered by the task context's OUT_OF_SCOPE, style preferences without a project rule, or restatements of a gate finding. When more than ten candidates exist, keep the ten with highest concrete impact and state how many were dropped.
