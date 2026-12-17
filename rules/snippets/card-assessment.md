# Card Assessment

Read this file when you create a card, complete or review its contract, or raise an assessment field. It defines the fields `DIFFICULTY`, `RISK`, and `SCALE`, the `SIZE` that Kander derives from them, and the gates and documents they select. Card content stays in `snippets/card-content.md`.

### Assessment Fields

- A card that `kander new` or `kander issue import` creates has three header lines immediately after `SIZE`: `- DIFFICULTY:`, `- RISK:`, and `- SCALE:`. A line may be empty while the card is in `backlog/`. Before `todo/`, each line holds one value of its list below.
- Assess each field on its own. Choose the highest level whose condition matches the planned change, and name the matching condition of each field in `SELF_REVIEW`. Never write numbers, and never add the fields into one score.
- Only for `RISK`: when you cannot decide between two levels, choose the higher one. For `DIFFICULTY` and `SCALE`, decide by the conditions only; a doubt is not a condition.
- Group membership grants no exemption: assess every member on its own.

### DIFFICULTY

How hard it is to make the change correct. It selects the executing agent, model, and reasoning effort (`snippets/commands/start.md` "Start Parameters and Metadata").

- `routine`: a mechanical change that follows an existing pattern: text, a rename, a configuration value, one more entry in an existing table or list, tests only, or documentation only. It makes no new logic decision.
- `standard`: new logic inside one module, with an existing pattern to follow, that targeted tests can verify.
- `hard`: concurrency, ordering, retry, reconnection, generations, or a state machine; correctness that depends on an invariant outside the changed code (coordination across modules); or platform-specific behavior.
- `frontier`: the design is still open at creation; the card revises a design whose assumptions failed; the card is the contract card of a task group; or no implementation exists to follow, so the work needs research or experiments. A follow-up card that only applies deferred or non-blocking findings is not `frontier` by that fact alone.

### RISK

The cost of a defect that passes review.

- `low`: a defect is visible at once and easy to revert: documentation, text, tests, cosmetic UI, or an internal refactor that tests cover.
- `medium`: a change of user-visible behavior: UI or CLI behavior, an output format, a configuration default, or a data or JSON shape whose only consumer is in the same repository.
- `high`: a contract across a boundary (a schema, protocol, DTO, persistent format, or an API between processes, between applications, or between a server and its clients); persistent state, transactions, or recovery; or compatibility with older clients, older servers, older versions, or stored data.
- `critical`: authentication, authorization, credentials, pairing, cryptography, signing, or another trust boundary; an irreversible data migration or deletion; or a release, code signing, a store submission, or a distribution channel.

### SCALE

The amount of work and coordination. It selects the card documents.

- `S`: no condition of `M` or `L` matches. The whole change and its verification go into one `IMPLEMENTATION` entry.
- `M`: at least one of these conditions matches:
  - The change spans two or more modules, and a later step needs the result of an earlier step. A module is a top-level component of the project: a group of packages, a library, a service, or an application. A single package is not a module by itself. Documentation, the changelog, and the tests of a changed module are not another module.
  - The change migrates existing data, configuration, or a storage format.
  - Verification needs more than one platform, more than one device, or a manual step.
- `L`: the work has phases, or it carries a release or rollback plan. First check whether the phases are goals the user can accept on their own, and split those that are (`KANDER-TASK-GROUP-RULES.md` "Task Splitting and Task Groups"). Work with one goal stays one `L` card, however large. The card states that reason in `plan.md`, and its independent card review must accept that reason.

### Derived SIZE, Card Review, and Documents

- Kander derives `SIZE`: `large` when `DIFFICULTY` is `hard` or `frontier`, or when `SCALE` is `L`; otherwise `small`. `RISK` does not change `SIZE`. Kander writes the derived value when it creates the card and on each `update` of `spec.md`. Keep the `SIZE` line as `kander show` prints it: Kander refuses a different `SIZE` value. While the fields that decide `SIZE` are empty, `SIZE` keeps its written value.
- `DIFFICULTY` selects the execution agent tier (`snippets/commands/start.md` "Start Parameters and Metadata"). `SIZE` still selects the review stage scale (`KANDER-REVIEW-RULES.md` "Review Stages") and the `size` of the board snapshot.
- The independent card review of `snippets/card-content.md` "Post-Creation Self-Review" is required when `DIFFICULTY` is `frontier`, `SCALE` is `L`, `RISK` is `critical`, or the card is a task group member.
- `SCALE` selects the documents. For `S`, the plan and the records go into `IMPLEMENTATION`, and completion needs a non-empty `SUMMARY`. For `M` and `L`, the plan goes into `plan.md`, and completion needs a non-empty `report.md`. Kander never adds or removes sections: when `SCALE` is `S` and the card has no `IMPLEMENTATION` and `SUMMARY` sections, add both; when `SCALE` is `M` or `L`, you may remove the empty sections that `kander new` wrote.
- From `todo/` on, the three fields are frozen with the contract (`snippets/card-content.md` "Contract and Records"). A contract decision may raise a field. Kander refuses a lower value, also with a contract decision.

### Cards Without the Fields

- A card whose header has none of the three lines keeps the `SIZE` rules: `large` cards and task group members need the independent card review; `small` cards use `IMPLEMENTATION` and `SUMMARY`; `large` cards use `plan.md` and `report.md`. After `todo/`, changing `SIZE` uses the contract-decision update flow.
- Where Kander needs the fields of such a card, it reads `SIZE: large` as `hard`, `high`, `M`, and `SIZE: small` as `standard`, `low`, `S`. For the executor, such a card uses the `hard` tier for `SIZE: large` and the `standard` tier for `SIZE: small`.
- While such a card is in `backlog/` with its contract not frozen, you may add all three lines in one update; the card then follows this file. After `todo/`, adding the lines is a contract change, and no value may be lower than the value Kander reads for the card.
- To choose `SIZE` for such a card, choose `large` when any of the following holds, otherwise `small`; when unclear, choose `large`:
  - Scope: several modules or phases, a release or rollback plan, or verification beyond a single targeted test run (so `plan.md` is needed to stay reviewable).
  - Contract: adds or alters a schema, protocol, DTO, message, or interface shared across a module, process, platform client, or repository boundary, including one producer with a single consumer, whether or not this card touches every side.
  - State: adds or alters concurrency, ordering, generation or epoch semantics, retry or reconnect behavior, or a state machine.
  - Security: touches authentication, authorization, credentials, signing, cryptography, or another trust boundary.
  - Uncertainty: a design choice is still open at creation, the card is a contract card of a task group, or it revises the design of an earlier delivery whose assumptions failed. A follow-up card that only applies deferred or non-blocking findings does not meet this by that fact alone.
