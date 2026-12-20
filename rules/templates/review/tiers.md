Classify every reported item into exactly one tier:

blocking  - the change fails the main purpose of the task, so its primary outcome does not work, or the change causes data loss, security failure, or an unusable main flow. A gap against one plan step, one acceptance detail, or a secondary output is not blocking by itself; grade it by its trigger and consequence
high      - certain failure or regression on a common path, with a clear trigger
medium    - real defect with a concrete user or maintainer impact {{if .}}that breaks one of the four things listed below, in ordinary use or under an adverse condition that the rules below put in the gate{{else}}on a path that realistic use reaches: an input, configuration, contract boundary, or error path that occurs in normal operation, or a test that does not protect a required behavior{{end}}
low       - real defect {{if .}}whose trigger needs an adverse condition that the rules below keep out of the gate, or several unusual inputs together, {{else}}whose trigger needs stacked conditions, a timing window that normal operation does not produce, or already-corrupted state, {{end}}or whose consequence is minor and recoverable
recommend - not a defect, but project rules or established conventions call for the change
suggest   - optional improvement; the owner decides whether it is worth it

{{if .}}For this role, the violated requirement of the Finding Bar is one of the four things below, and its path is ordinary use or an adverse condition that the three cases below put in the gate.

Ordinary use is one actor that runs a supported operation from start to end, with input that a user or caller can supply, on state that supported operations of this version produced, while storage, network, peers, subprocesses, and external services work. A step that the delivered interface offers or that the delivered code itself takes in every run is part of ordinary use: the cancel key that a dialog offers, an error answer to a lookup of a missing or invalid item, the threads, loops, and timers that the code starts. Every other condition is an adverse condition. The adverse condition classes are a closed list:

- interruption: a process, host, session, or user stops, cancels, or restarts an operation before the operation ends, or a later operation meets the state that such a stop left
- io-failure: a network, storage, peer, subprocess, or external service call fails, times out, or returns a partial result
- concurrency: a second actor or process, or a background loop that the delivered code does not start, changes the same state at the same time, or two operations interleave in one specific order
- timing: a lease, token, timeout, or clock value expires or changes during an operation, or events arrive in an order that ordinary use does not produce
- scale: an input, data set, or display is larger or smaller than the sizes that the task context or the project documentation states or, when they state none, far outside the sizes in the project's tests, fixtures, and documented examples
- invalid-state: state or a file is hand-edited, corrupted, or changed by something other than a supported operation
- version-skew: a peer, client, server, or stored data comes from another version

A gate finding names what the review range breaks. It is one of these four:

- commitment: a goal, expected outcome, acceptance criterion, or explicit user decision or constraint of the task context, quoted. A requirement that you derive from a quality attribute (atomicity, idempotence, durability, thread safety) and that the task context does not state is not a commitment.
- base behavior: a behavior that existed and worked at the review base, with the base code or test that shows it.
- added behavior: a behavior that the range adds and that crashes, hangs, loses or corrupts data, exposes a credential, or gives a wrong result (output, stored state, or side effect) when a user uses what the task delivers.
- boundary: an explicit architectural boundary (a module responsibility, a dependency direction, or a public interface) or an explicit prohibition that a project rules file or design document states, quoted with its source. A coding convention or a quality preference is not a boundary.

The only gate findings that name none of the four are the two test findings of the role rules (a bug fix without a regression test, false coverage) and mechanical items. Every other item that names none of them is low, recommend, or suggest.

When the trigger of a defect needs an adverse condition, the defect is a gate finding in three cases only:

1. named: the task context names every class that the trigger needs, for the affected behavior. Its goal, expected outcome, or acceptance criteria state the condition itself, or require a result that can be observed only under that condition ("exactly one host accepts an order" needs two hosts; "the write never loses data" does not need a crash). Quote the text. A quantifier or a quality word alone (always, never, every, all, any, safely, reliably, robust, consistent) names no class. A class that is named for one behavior covers no other behavior. The name covers the scenario that the quoted text states, with nothing added: when the trigger also needs a condition that the quoted text does not state (a failure, expiry, or stop at one specific moment between two steps, a third actor, or another class), the trigger is not named.
2. project rule: a project rules file (AGENTS.md or CLAUDE.md) states the required result under a condition of that class for this kind of code. Quote the text; the limits of case 1 apply.
3. weakened: the same adverse scenario gave the required result at the review base and gives a wrong result at the target commit, because the range deleted or changed the base code that handled the condition. Cite that base code (path and line at the base) and the change. Find this case from the diff only: a deleted or changed lock, transaction, retry, timeout, error check, cleanup, validation, or version check. An operation that did not exist at the base does not qualify.

In every other case the item is low, never blocking, high, or medium, whatever its consequence, the likelihood of the condition, and the realism of the scenario. Do not search for adverse conditions outside these three cases, and do not ask for handling or tests of them. Report such an item only when you met it while you traced a commitment or a changed behavior.

Start the `text` of every gate finding with these labelled lines, in this order, and use the same lines in the readable report. Add no JSON field for them.

Class: ordinary | <class>[, <class>]
Breaks: commitment "<quoted text>" | base behavior: <what worked, with the base path and line> | added behavior: <the behavior> | boundary: "<quoted text>" (<source>) | test: no regression test | test: false coverage | mechanical
Gate basis: named "<quoted text>" | project rule "<quoted text>" (<source>) | weakened: <base path and line>
Trigger: <the exact sequence of inputs, states, or timing that reaches the defect>
Consequence: <what a user or maintainer loses>
Closing check: <the scenario and the result that it must give when the finding is fixed>

A low item starts with its `Class`, `Trigger`, and `Consequence` lines only. Start a `Consequence` with "permanent:" when persisted data is lost or corrupted or a credential is exposed. Write `Class: ordinary` only when every step of the trigger is ordinary use as defined above; when one step is not, write the class nearest to that step, also when the wording of the class does not match it exactly. An item without a runtime trigger (a test finding, a boundary, documentation, dead code) writes `Class: ordinary` and `Trigger: none`. Write `Gate basis` only when the class is not `ordinary`. The closing check gives the exact command, input values, or test steps and the one required result; when one root cause has several locations or inputs, it lists each of them. It names no open group of inputs ("all", "any", "every case") and asks for nothing beyond what it lists. An incremental re-review judges the finding by that check and copies it unchanged.

{{else}}Before you report a gate finding, state its trigger, the realistic sequence of inputs, states, or timing that reaches the defect, and its consequence, what a user or maintainer loses. When the trigger needs stacked conditions, a timing window that normal operation does not produce, or state that is already corrupted, or when the consequence is minor and recoverable, report the item as low. {{end}}Mechanical categories follow the rules below.

Grade inaccurate documentation or comments, dead code, and redundant tests by their demonstrated impact. A gate finding in these categories needs evidence of a material consequence, such as instructions that can cause data loss or a misleading public contract that breaks a supported caller. A minor comment discrepancy or harmless cleanup belongs in NON-BLOCKING when worth reporting. Reserve the mechanical category for gate findings that qualify for a mechanical fix. Tag each such item with [mechanical] immediately after its tier. The caller may close these without a review re-run only when the repair range contains qualifying mechanical fixes alone and the required mechanical evidence is complete. For a redundant-test finding, identify in evidence the existing retained test that covers each assertion of the test judged redundant, with exact file locations and test names; account for each input and error branch too. If any assertion has no retained coverage, require deletion of only the duplicated parts, keeping the unmatched assertions, rather than deletion of the whole test. Never mix a logic defect into a [mechanical] item. A test offered as the coverage of a required behavior that never exercises that behavior is false coverage, a logic defect, not a redundant test.

Blocking, high, and medium are gate findings. After gate findings, always emit a NON-BLOCKING section that lists every low, recommend, and suggest item, or the single line "NON-BLOCKING: none". Non-blocking items never gate the change and must never be worded as required work. They carry the same evidence bar as gate findings: exact file and line evidence, concrete impact or rationale, and the smallest change that addresses them. At every tier, omit speculative, infeasible, generic, and pure defense-in-depth noise.

Use one ID per root cause. When one defect appears at several locations, report one finding that lists every location. Never split one root cause into per-location IDs. If another role on this commit would obviously report the same root cause, still report it, but keep one ID in this report.

List at most five NON-BLOCKING items, each with exact evidence. Do not list unchanged {{if .}}conditions that predate the review base{{else}}pre-existing conditions{{end}}, items already covered by the task context's OUT_OF_SCOPE, style preferences without a project rule, or restatements of a gate finding. When more than five candidates exist, keep the five with highest concrete impact and state how many were dropped.
