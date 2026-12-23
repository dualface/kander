# Legacy Task Group Conversion

## Converting Unfinished Legacy Task Groups

Kander v2 imports v1 boards that contain legacy task groups without blocking the project or ordinary cards, but v2 no longer executes legacy task groups or dispatches. Completed task groups (all members in `done`, `archived`, or `trash`) stay read-only as history. Unfinished legacy task group cards (cards carrying a non-empty or duplicate `TASK_GROUP`, `DISPATCH_ID`, or `EXECUTION_EPOCH` header in `backlog`, `todo`, `working`, or `review`) must be converted to standalone cards or ended before work continues.

### 1. Inspect the group and ask the user first

Before modifying or ending any card:

1. List cards with `kander list` and read each unfinished group member (`kander show <task-id>` and `kander show --brief <task-id>`).
2. Find every unfinished ordinary card whose `PREREQUISITES` references the task group ID.
3. Check whether any unfinished member already has a review plan (`kander show <task-id> --document reviews/plan.json`) or `## DISPATCHES` release records, or an active claim held by another executor (`kander show --brief <task-id>`).
4. **Ask the user for explicit confirmation before changing contracts, converting frozen cards, creating replacement cards, or archiving/trashing cards.** Confirm which members should be converted in place, which should be replaced by new standalone cards, which should be discarded (`trash` or `archived`), and what `PREREQUISITES` ordinary dependent cards should point to. Keep the user's decision text in a UTF-8 file for `--contract-decision-file` and `--decision`.

Never attempt to convert a card while another executor holds an active claim on it; resolve or release the active execution first.

### 2. Rewrite dependencies in strict order

**Always update unfinished ordinary cards that reference the task group ID BEFORE converting any member out of that group.**

Kander refuses to remove `TASK_GROUP` from a member while any unfinished ordinary card still lists that group ID in `PREREQUISITES`, so dependent cards cannot become startable prematurely as members leave the group.

1. For each unfinished ordinary card referencing `<group-id>`:
   - Prepare a UTF-8 `spec.md` replacing `<group-id>` in `PREREQUISITES` with the concrete member task IDs (including any replacement standalone card IDs if a member will be replaced rather than converted in place). Never add a new task group reference.
   - Publish the update:
     - In `backlog` (when not contract-frozen):
       `kander update <ordinary-id> --document spec.md --file <spec-file> --expect-revision <rev>`
     - In `todo`, `working`, or `review` (or a frozen `backlog` card):
       `kander update <ordinary-id> --document spec.md --file <spec-file> --expect-revision <rev> --contract-decision-file <decision-file>`
2. Once no unfinished ordinary card references `<group-id>`, convert or replace the group's unfinished members.

### 3. Per-state commands for unfinished members

When converting a card in place, prepare a UTF-8 `spec.md` that removes `TASK_GROUP` (or leaves it blank), `DISPATCH_ID`, and `EXECUTION_EPOCH`, and replaces any group ID in its own `PREREQUISITES` with concrete task IDs (or `N/A`). Keep all other managed fields and managed sections verbatim.

- **`backlog`**:
  - Convert in place:
    `kander update <task-id> --document spec.md --file <new-spec> --expect-revision <rev>`
    (Add `--contract-decision-file <decision-file>` if the card's contract is frozen.)
    Then move to `todo` with `kander pick <task-id>` and start with `kander start <task-id>`.
  - Or discard:
    `kander move <task-id> trash --result trashed --reason "<reason>" --decision "<decision-ref>"`
    (Or `archived --result cancelled|duplicate|wontfix`.)

- **`todo`**:
  - Convert in place (requires a user decision because `todo` contracts are frozen):
    `kander update <task-id> --document spec.md --file <new-spec> --expect-revision <rev> --contract-decision-file <decision-file>`
    Then start with `kander start <task-id>`.
  - Or discard:
    `kander move <task-id> trash --result trashed --reason "<reason>" --decision "<decision-ref>"`
    (Or `archived --result cancelled|duplicate|wontfix`.)

- **`working` (imported without an active claim)**:
  - If the card has **no** conflicting group review plan or dispatch release gate, convert in place (allowed without an active claim when converting a retired spec; `--expect-revision` and `--contract-decision-file` remain required):
    `kander update <task-id> --document spec.md --file <new-spec> --expect-revision <rev> --contract-decision-file <decision-file>`
    Then take over execution with an explicit agent:
    `kander resume --agent <configured-agent> --decision "<decision-ref>" [--base <full-SHA>] --message "<message>" <task-id>`
    (Imported cards have no local execution credentials, so `--adopt` and native `kander resume` without `--agent` are rejected. In a project bound to a Git repository without a recorded delivery commit on the card, pass `--base <full-SHA>` naming the commit to branch from.) Then finish normally.
  - If the card already has a group review plan or dispatch release records that would block in-place completion (or the user prefers a clean standalone card), replace it:
    1. Create a new standalone card with `kander new <type> <slug> "<title>"` and copy the remaining contract into it with `kander update`.
    2. Point dependent ordinary cards' `PREREQUISITES` to the new task ID.
    3. End the old card:
       `kander move <old-task-id> archived --result cancelled --reason "<reason>" --decision "<decision-ref>"`

- **`review` (imported without an active claim)**:
  - If the card has **no** conflicting group review plan or dispatch release gate, convert in place with:
    `kander update <task-id> --document spec.md --file <new-spec> --expect-revision <rev> --contract-decision-file <decision-file>`
    Then take over execution with an explicit agent:
    `kander resume --agent <configured-agent> --decision "<decision-ref>" [--base <full-SHA>] --message "<message>" <task-id>`
    (Pass `--base <full-SHA>` when the project is bound to a Git repository and the card has no recorded delivery commit; if the card has no closed review plan yet, move it back to `working` with `kander move <task-id> working` to open or skip review.) Complete review, delivery, and `kander move <task-id> done --result completed`.
  - If the card already has a group review plan or dispatch records that block in-place completion, create a replacement standalone card with `kander new` + `kander update`, update any dependents, and archive the old card with:
    `kander move <old-task-id> archived --result cancelled --reason "<reason>" --decision "<decision-ref>"`

Leftover historical `dispatches/` documents in a converted card's directory remain read-only history and do not prevent starting or completing the converted standalone card.
