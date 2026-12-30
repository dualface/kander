# Formal Verification of State Machines

Kander defines and proves state machines in Lean 4 and generates Go decision kernels from them. Production and `go test ./...` use the checked-in Go packages without a Lean installation.

## Layout

| Path | Content |
| --- | --- |
| `formal/lean-toolchain` | The exact Lean version (`leanprover/lean4:v4.35.0`) |
| `formal/lakefile.toml`, `formal/lake-manifest.json` | The Lake project; it has no dependencies (no Mathlib) |
| `formal/KanderFormal/Dsl.lean` | Types, values, expressions, declarations, conformance |
| `formal/KanderFormal/Semantics.lean` | `eval`, `step`, `run`, `Reachable`, the generic theorems |
| `formal/KanderFormal/Typing.lean` | The type checker `Machine.wellTyped` and its consequences |
| `formal/KanderFormal/Obligations.lean` | The proof obligation template `SafetyCert` and shape lemmas |
| `formal/KanderFormal/EvalLemmas.lean` | Evaluation lemmas for the binder, array, and Boolean forms |
| `formal/KanderFormal/Machines/*.lean` | Machine definitions (the single source of each machine) |
| `formal/KanderFormal/Proofs/*.lean` | Machine, workflow and refinement proofs. Scalar machines share the helpers in `Proofs/Scalar.lean`. |
| `formal/KanderFormal/Registry.lean` | Registered machines, vector bounds, audited theorems |
| `formal/KanderFormal/Gen/*.lean` | Go emitter, test emitter, vector emitter, JSON encoding, SHA-256 |
| `formal/Main.lean` | The `kander-formal` executable (`gen`) |
| `formal/Audit.lean` | The axiom audit |
| `internal/statemachine/<machine>/` | Generated kernel, generated test, `testdata/vectors.jsonl` |
| `internal/statemachine/vectortest/` | Hand-written replay of differential vectors |
| `scripts/formal-gen.sh`, `scripts/formal-check.sh` | Regeneration and the read-only check |
| `.github/workflows/formal-checks.yml` | The Linux CI job |

The [registry](../formal/KanderFormal/Registry.lean) generates 68 Go packages. The example exercises the toolchain. [The audit](../formal/Audit.lean) follows definitions from `UnifiedStep` and requires all 67 production machines to occur in the transition dependencies.

## Definition Language

A machine is a Lean value of type `Machine` (a deep embedding). Names are lowerCamel ASCII identifiers; the emitter capitalizes them for Go.

### Declarations

- `enums`: named enums with 1 to 64 constructors.
- `params`: natural number parameters. Every parameter value is allowed; a statement quantified over `Params` holds for all of them.
- `fields`: state fields with a declared type and an initial value. Initial values are literals; a bounded natural number starts at 0 (it must conform when every parameter is 0, see `Ty.conforms_zero`). The initial value of an array field is the value of every element, because the length is a parameter (`initVal`); the initial state therefore depends on the parameters (`initial m p`).
- `events`: a name, typed arguments (scalars or sets), a Boolean guard, and a list of assignments `(field, expression)`. Assignments are simultaneous: every right-hand side reads the pre-state, and a field is assigned at most once.
- `queries`: derived values, a name, an expression type, and a body over state and parameters.

### Value Types

| DSL type | Meaning | Go representation |
| --- | --- | --- |
| `.scalar .bool` | Boolean | `bool` |
| `.scalar (.enum e)` | A constructor of enum `e` | `type E uint8` with constants `EC` and `ECount` |
| `.scalar (.nat b)` | A natural number `n ≤ p b` for parameter `b` | `uint64` (parameters are `uint32`) |
| `.map k t` | One scalar of type `t` per constructor of enum `k` | `[KCount]T` |
| `.set e` | A finite set of constructors of enum `e` | `type ESet uint64` with `Has`, `With`, `Without` |
| `.arr b t` | Exactly `p b` elements of `t` (a scalar or a set) for parameter `b` | `[]T` |

### Expressions

| Form | Meaning |
| --- | --- |
| `boolLit`, `enumLit e c`, `natLit n` | Literals; `n < 2^32` |
| `field f`, `param x`, `arg a` | Pre-state field, parameter, event argument |
| `cmp op a b` | `eq`, `ne` on any type (arrays compare by content); `lt`, `le`, `gt`, `ge` on naturals |
| `add a b`, `sub a b` | Natural addition; subtraction below zero is undefined |
| `and`, `or`, `not` | Boolean; both operands of `and`/`or` are evaluated |
| `ite c t e` | Only the selected branch is evaluated |
| `get m k`, `put m k v` | Map read and functional update |
| `mem s x`, `insert s x`, `erase s x` | Set membership and functional update |
| `aget a i`, `aput a i v` | Array read and functional update; an index outside the array is undefined |
| `afill a lo v` | The array or map `a` with every entry at index `lo` or above set to `v` |
| `any lo hi body` | Whether `body` holds for some `i` with `lo ≤ i < hi` |
| `first lo hi body` | The least such `i` for which `body` holds, else `hi` |
| `setOf e body`, `mapOf k body` | The set of constructors of `e` for which `body` holds; the map from each constructor of `k` to `body` |
| `bvar k` | The variable of the `k`-th enclosing `any`, `first`, `setOf`, or `mapOf`, 0 being the innermost |

`any`, `first`, `setOf`, and `mapOf` evaluate `body` for every index or constructor; one undefined evaluation makes the whole expression undefined.

An undefined expression (subtraction below zero, an array index outside the array) refuses the event, or makes a query return `ok = false`. A well-typed machine has no other undefined expression.

## Semantics and Generic Theorems

`step m p s e : Option State` looks up the event, binds its arguments (refusing a wrong count or a value outside its declared type or bound), evaluates the guard, evaluates every right-hand side in the pre-state, checks each value against the target field's declared type and bound, and applies all assignments at once. `none` means refused. `run` is the total form the Go `Step` implements: a refused event returns the original state and `false`.

These theorems hold for every machine and are registered in `Registry.genericTheorems`:

| Theorem | Statement |
| --- | --- |
| `run_refused_unchanged` | A refused event leaves the state unchanged |
| `run_accepted_iff`, `step_deterministic`, `run_deterministic` | One state, parameter value, and event give one result |
| `step_assign_reads_prestate`, `wellTyped_assign_reads_prestate` | Each assigned field receives its right-hand side evaluated in the pre-state |
| `step_unassigned_unchanged` | A field no assignment targets keeps its value |
| `step_refuses_out_of_bound` | An assignment outside its declared type or above its parameter bound refuses the event; nothing wraps or clamps |
| `step_preserves_conforms`, `initial_conforms`, `reachable_conforms` | Every reachable state of a well-typed machine conforms to its declared types and bounds, for every parameter value |
| `SafetyCert.reachable` | The obligation template below |

Determinism is also structural: `step` is a Lean function.

## Proof Obligations

Each machine registers, in its `Proofs/` file:

1. `wellTyped : M.wellTyped = true`, proved by `decide`.
2. A `SafetyCert M`: an invariant `Inv : Params → State → Prop`, `init : ∀ p, Inv p (initial M)`, and `step : Inv p s → step M p s e = some s' → Inv p s'`.
3. `reachable_inv`, derived through `SafetyCert.reachable`: every reachable state satisfies the invariant, for every parameter value.
4. Machine-specific safety properties as corollaries of the invariant (for the example, `reachable_sealed_passed`).

A machine with arrays or binders is easier to prove through a model: Lean functions for its state and events, an encoding into a machine state, and one theorem that every event the definition accepts on an encoded state decodes to a model event and yields the encoding of the model's result (`step_enc` in `Proofs/ReviewObligationModel.lean`). `EvalLemmas.lean` turns the evaluation of `any`, `first`, `setOf`, `mapOf`, array updates, and Boolean operators into ordinary Lean values. Machine-specific theorems are then proved on the model and carried over through the encoding.

`Obligations.lean` provides the shape lemmas (`conforms_bool`, `conforms_nat`, `conforms_enum`, `conforms_map_enum`, `conforms_set`, `bindArgs_nil`, `bindArgs_cons`) that turn a conforming state and event into explicit components. `Proofs/Example.lean` shows the pattern: an explicit state constructor `mk`, a `shape` lemma, and one case per event that evaluates the guard and assignments with `simp`.

Proofs never use `sorry`, custom axioms, or `native_decide`. The axiom audit (`formal/Audit.lean`) checks every declaration of every `KanderFormal` module, not only the registered ones, and allows only `propext`, `Classical.choice`, and `Quot.sound`. It also fails when a registered theorem is missing or a machine registers none.

## Generated Go Interface

For each registered machine `m`, `kander-formal gen` writes three files below `internal/statemachine/m/`:

- `zz_generated.go`, starting with `// Code generated by kander-formal; DO NOT EDIT.` and the path and SHA-256 of the definition file. It declares:
  - one `uint8` type per enum with its constants and `Count` constant, and one bit-set type per enum used in a set;
  - `Params` (one `uint32` field per parameter) and `State` (one field per state field);
  - `Event`, a sealed interface, and one struct per event (`type Claim struct{}`, `type Review struct { Role Role; Pass bool }`); the choice of one struct per event keeps arguments typed and makes the event set closed;
  - `Initial(p Params) State`;
  - `Step(s State, e Event, p Params) (State, bool)`: a refused event, including an argument outside its range, returns `s` and `false`;
  - one function per query, `func Q(s State, p Params) T`, or `(result T, ok bool)` when the body can be undefined: it contains a subtraction or an array read or update (`aget`, `aput`).
- `zz_generated_test.go`: the vector alphabet as Go values, canonical JSON encoders, and `TestVectors`.
- `testdata/vectors.jsonl`: the differential vectors.

Generated code uses no reflection. `Step` allocates only for array updates: `aput` and `afill` copy the array (`slices.Clone`) and never write the caller's state. `any`, `first`, `setOf`, and `mapOf` become loops. Pure (`!mayFail`) subexpressions are inlined directly according to Go operator precedence so the output stays compact and `gofmt`-clean, while potentially undefined `and`/`or` operands are evaluated strictly before combining and `ite` evaluates only the taken branch. Naturals are `uint64` inside the kernel; literals stay below 2^32, parameters are `uint32`, and there is no multiplication, so no expression overflows.

The hand-written shell around a kernel only projects persisted records into a kernel `State`, persists, and runs transactions, processes, and network calls. Every decision the kernel covers goes through the generated `Step` or a generated query.

## Differential Vectors

The registry declares, per machine, a depth (at least 4 for the example), the parameter sets, and the values tried for natural number arguments. The alphabet is every event with every argument combination from those domains (enum arguments use every constructor, Boolean arguments both values, set arguments every subset). A machine whose full alphabet is too large to walk registers its alphabet as an explicit event list instead.

`Gen/Vectors.lean` evaluates the Lean semantics on every state reachable within `depth - 1` events from each parameter set's initial state, for every event of the alphabet, and writes one JSON line per step: the parameter set index, the state, the event index, whether it was accepted, the next state, and the query results of the state. The first line is a header with the machine name, depth, parameter sets, and alphabet.

`vectortest.Check` checks the header against the Go alphabet and parameter sets, then walks every event sequence of length `depth` from each initial state through the Go `Step`, looks each step up in the Lean rows, and compares the acceptance flag, the next state, and the query results byte for byte through the canonical encoding. It fails on a missing row, a mismatch, a duplicate row, or a row no sequence reaches. For the example this replays 48,312 steps.

A machine can also register targeted traces that go past the depth bound. `Gen/Vectors.lean` writes them to `testdata/traces.jsonl`, every trace once per parameter set. The generated test does not read this file: a hand-written `traces_test.go` in the kernel's package calls `vectortest.ReplayTraces`, which compares each step like `Check` and fails unless every parameter set replays every trace. Every package with a `traces.jsonl` has this test. When a trace uses events outside the registered alphabet, the generator lists them as `traceEvents` in `zz_generated_test.go`, and the hand-written test adds them to `vectorEvents`. `Check` does not walk them, because its work grows with the alphabet size to the power of `depth`: the 246 trace events of `reviewdisposition` would raise its 4.9 million sequences to about 7.4 billion.

## Commands

```sh
scripts/formal-gen.sh
scripts/formal-check.sh
```

Both scripts add `~/.elan/bin` to `PATH` when available. Elan selects the version in `formal/lean-toolchain`. `formal-check.sh` runs `lake build` (failing on any `sorry` warning), the axiom audit (`lake env lean Audit.lean`), regenerates into a temporary directory and compares every generated file byte for byte (listing each differing, missing, or stale file), checks every header digest against `sha256sum` of its source file, and runs `gofmt -l`, `go vet`, and `go test` on `internal/statemachine/...`. The build can update the local Lake cache. The script leaves checked-in kernels and vectors unchanged.

## CI

The [formal job](../.github/workflows/formal-checks.yml) runs for changes to formal paths on pushes to `main` and pull requests targeting `main`. It also accepts manual runs. The job checks pinned toolchain downloads, builds the Lean project, audits declarations, regenerates to a temporary directory and checks the Go kernels. The [retirement-boundary job](../.github/workflows/distributed-checks.yml) separately checks upgrades, standalone execution and handoff.

## Trust Boundary

The [entry inventory](workflow-entry-coverage.md) identifies HTTP routes, embedded reads, operations and background work. The [production model](formal-verification-unified-refinement.md) relates executable decisions to their service projection. Its external assumptions cover Lean's kernel and standard axioms, the generators, storage and locking, clocks and scheduling, Git and issue providers, and human review input. Go tests compare concrete adapters with the projected facts. The proofs rely on the adapter supplying those facts accurately.

## Single-task workflow

[UnifiedWorkflowModel](../formal/KanderFormal/Proofs/UnifiedWorkflowModel.lean) embeds an ordered task board, the holder and execution records, worker and order state, review, target integration, residuals and issue evidence. The [safety proof](../formal/KanderFormal/Proofs/UnifiedWorkflow.lean) establishes invariant preservation along arbitrary finite modeled paths. The [progress proof](formal-verification-unified-progress.md) supplies a continuation through review, integration, residual recording and completion, including a concrete example for both client restart choices.

### Recovery between a Git push and service confirmation

[TargetPushRecovery](../formal/KanderFormal/Proofs/TargetPushRecovery.lean) enumerates cuts between intent, push, interruption, lease expiry and confirmation. [InFlightPush](../formal/KanderFormal/Proofs/InFlightPush.lean) covers an overlapping push and authority replacement. [TargetDeliveryRecovery](../formal/KanderFormal/Proofs/TargetDeliveryRecovery.lean) combines recovery with the delivery receipt. [TargetRewriteProgress](../formal/KanderFormal/Proofs/TargetRewriteProgress.lean) handles external target changes, auto-merge references, response loss and client restarts. The [integration companion](formal-verification-integration-client.md) lists its Git and service assumptions.

### Review and rework

[ReviewBatchClosure](../formal/KanderFormal/Proofs/ReviewBatchClosure.lean) checks the batch revision, digest, originals, previous batch, Git evidence and sealing obligations. [ReviewReworkProgress](../formal/KanderFormal/Proofs/ReviewReworkProgress.lean) checks dispositions against assigned findings, author generation, revision and fix evidence. [ReviewedDelivery](../formal/KanderFormal/Proofs/ReviewedDelivery.lean) supplies the bridge to delivery. The unified runtime preparation guard checks exactly one card. General lemmas over lists still support reading and validating historical evidence.

### Issue provider progress

`IssueProviderModel.lean`, `IssueProviderInvariant.lean`, `IssueProviderSafety.lean`, `IssueProviderProgress.lean`, and `IssueProviderJoint.lean` compose the production `IssueResultSave`, `IssueResult`, `IssueResultDecision`, and `IssueAssessment` kernels with remote provider observation cuts (`beforePost`, `acceptedInvisible`, `beforeClose`), service restarts, CAS conflicts, evidence changes, reassessment (`Step.reassess`), new work versions (`Step.newWorkVersion`), definite rejections, and issue reopens.

- **Universal reachable-prefix progress (`IssueProviderProgress.reachable_prefix_classified_progress`).** Fixing any of the five intended terminal outcomes (`publishedOnly`, `equivalentOnly`, `declined`, `authorizedClose`, or `remoteAlreadyClosed`) and an optional sourced `UserGrant` (preserving `reconsider` verbatim via the production `IssueResultDecision.cls` scan and checking `IssueAssessment.freshConsent`), every prefix reachable from the real initial state is classified into (1) an unobservable pre-send cut (`beforePost` or `beforeClose`), (2) a missing sourced external input (`MissingInput`, paired with converse impossibility theorems `equivalent_cannot_publish_without_new_version`, `clean_without_visible_comment_cannot_be_equivalent`, and `open_without_yes_grant_cannot_close`), or (3) a finite `ClientStep` suffix (preserving `workVer`, `stateVer`, `existingComments`, and `workSet` without fabricating external inputs) reaching that outcome with independent `PersistedStore` read-back (`durableReadBack`, returning `none` before any save commits) and monotonic preservation of both prior close consents and prior result records.

- [IssueProviderJoint](../formal/KanderFormal/Proofs/IssueProviderJoint.lean) relates delivered work to issue results, including negative cases for changed reports and historical work sets. Live admission binds a single task ID and spec digest.
- **Indistinguishability, permanent-absence safety, and negative controls (`IssueProviderSafety`).** `publication_cuts_indistinguishable` and `close_cuts_indistinguishable` exhibit two real reachable histories with identical client-visible observations (`0` vs `1` actual provider writes), proving no blind retry can be safe. `permanent_pub_uncertainty_safe_and_unreachable` and `permanent_close_uncertainty_safe_and_unreachable` prove that without new resolving remote evidence, any finite sequence of inspections, restarts, CAS conflicts, and retries preserves the blocked state, performs zero extra provider writes, and never satisfies a terminal outcome. `reopened_old_consent_cannot_close` (using `NoFreshConsentStep` over the parameterized `StepM` relation backed by `IssueAssessment.freshConsent`, matching `hasPriorYesReference` in `internal/issue/result_sync.go`, allowing fresh re-inspected tokens paired with historical grants) and `reopened_stale_token_refused` verify that a reopened issue cannot be closed with an earlier version's consent or stale token, while `mutated_consent_guard_breaks_zero_extra_close` proves that mutating `StepM true` to `StepM false` on a reachable reopened state breaks `providerCloses = sReopen.providerCloses` (`1 -> 2`).
- **Liveness assumptions (separated by boundary):**
  - *Storage:* atomic board/receipt persistence and intact `issue-results/` records across restarts, with revision/count room within kernel bounds.
  - *Service:* eventual availability of `issues/results/view` and `issues/results/save` and absence of indefinite competing CAS starvation.
  - *Provider:* accurate complete comment listings and state versions, eventual visibility of an accepted write (`acceptedInvisible → visible`) or a definite rejection/external state transition.
  - *Human / authorization:* timely provision of a fresh explicit user decision and reference (`yes`/`no`, `reconsider` after refusal, or fresh consent after reopen) for the current observation token.

## Adding a State Machine

1. Write `formal/KanderFormal/Machines/<Name>.lean` with one `Machine` value. Prefer one `def` per event so proofs can case on them.
2. Write `formal/KanderFormal/Proofs/<Name>.lean`: `wellTyped` by `decide`, the invariant, `init`, `step_inv`, a `SafetyCert`, `reachable_inv`, and the safety corollaries.
3. Register the machine in `Registry.entries` with its source path, vector bounds (depth at least 4 unless the report records why not), and theorems; import the proof file in `Registry.lean`.
4. Run `scripts/formal-gen.sh`, then `scripts/formal-check.sh`, and commit the definition, the proof, and the generated package together.
5. Route the production decision through the generated `Step` or query and add the refinement tests for each entry.

A DSL extension (a new type or expression) must extend `eval`, `infer`, the generic theorems, the Go emitter, the test emitter, and the vector encoding together, and keep the example machine passing. Later cards may extend the language and the generated interface but must not break them.

## Review Obligations and Review Plans (M9 to M11)

Two machines replace the hand-written decisions of `internal/board` for review plans, batches, and obligations:

| Machine | Definition | Kernel | Scope |
| --- | --- | --- | --- |
| `reviewobligation` | `Machines/ReviewObligation.lean` | `internal/statemachine/reviewobligation` | One plan member: the batches of its plan as it sees them, cycle binding, rebind position, drop obligations, dropped roles, the recovery record of a reset, completion |
| `reviewplan` | `Machines/ReviewPlan.lean` | `internal/statemachine/reviewplan` | One plan: creation, extension shape and admission, append, seal, rebind, target sync, batch retarget, drop, release, resolution, run, advance, view, close |

A task has its own obligation state. The plan kernel consumes query results from the obligation kernel on admission, sealing, closure and completion. The Go adapter checks the view hash, revision, run chain, Git evidence, findings and disposition before supplying integrity facts to the kernel. A close requires conclusions covering the current cycle for every required role. The `dropTakes` event decides whether dropping a batch creates an obligation. The adapter records each accepted obligation. The creation and sealing checks retain the legacy integrity flags for refusal tests. Ordinary single-task plans provide affirmative values.

Proofs, for every role list and every batch bound:

| Theorem | Statement |
| --- | --- |
| `ReviewObligation.debt_safety` | Whenever the machine accepts a completion, the independent observer of the history finds no review owed |
| `ReviewObligation.evidence_floor` | At a completion every debt of a drop or a planned reset is paid by a closed batch added after it arose, closed in the debt's cycle or later on a conclusion that covered the cycle current at the close; the no-plan record by a review of the current cycle |
| `ReviewObligation.release_once` | A released no-plan recovery record is not released again |
| `ReviewObligation.reachable_inv` | Every reachable state encodes a well-formed model state related to the observer of a history that reaches it |
| `ReviewObligation.counter_dropReleased`, `counter_releaseDrop` | The two counterexample traces of the replaced prototype refuse completion |
| `ReviewObligation.counter_staleClose` | After a reset, a batch that names the member cannot close on a conclusion that does not cover the current cycle |
| `ReviewObligation.witness_members`, `witness_twoResets`, `witness_releasedRole` | Its three witness traces complete (two members as two single-card traces) |
| `ReviewPlan.integrity_refused` | An advance, close, or resolution with a failed integrity fact is refused and leaves the state unchanged |
| `ReviewPlan.sealed_append`, `sealed_seal`, `sealed_admit` | A sealed plan takes a batch only when a member owes one, never with another seal |
| `ReviewPlan.create_groupFree_refused` | A negative legacy exclusivity fact refuses creation |
| `ReviewPlan.create_seal_groupCovered_refused`, `seal_groupCovered_refused`, `append_seal_groupCovered_refused` | A negative legacy coverage fact refuses any transition that seals a plan |
| `ReviewPlan.reachable_inv` | A reachable state without a plan is the initial state |

The independent observer (`Proofs/ReviewObligationObserver.lean`) reads only the event history. It gives every batch an identity in the order batches were added and keeps debts with their provenance: a drop of required batches and a planned reset owe one review per role, paid only by a closed batch with an identity at least that of the debt; a reset with no plan leaves a no-plan record kept across its release, which once a role applies needs a review of the current cycle; a rebind owes a batch from the member's first open batch on. The machine instead keeps positions and floors that a drop moves to the new end of the plan; `Proofs/ReviewObligationRel.lean` and `Proofs/ReviewObligationSafety.lean` prove the two agree. The observer follows the "Changed rule" of the prototype it replaces, with production's role set: a plan requires the union of its batches' roles, and a no-plan record remembers the roles a drop took out of the plan.

The hand-written shell is `internal/board/review_kernel.go`: it projects the plan, batch, closure, drop obligation, and recovery records into kernel states, runs kernel events, and persists what they accept in the existing record formats. Refinement tests check every production entrance that goes through a kernel: `internal/board/review_kernel_test.go` asserts that the projection after each write equals the kernel step from the projection before, and that a refused write leaves it unchanged. The same file walks every kernel state within a depth breadth first and drives the shell functions to each, comparing the projection after every step (`KANDER_OBLIGATION_REFINEMENT_FULL=1` raises the depth from 6 to 8).

The differential vectors of both machines use an explicit alphabet and depth 5: the full alphabet of every Boolean fact combination is too large to walk, and depth 5 keeps the replay within a few seconds.

Background: the TLA+ and Python prototype `experiments/review-obligations/` explored these obligations with bounded model checking. It is replaced by the machines above and removed; its counterexample and witness traces are Lean theorems now.

## Ordinary journal replay (M13 — retired after SQLite single-store cutover)

The file-WAL M13 kernels (`journalreplay`, `journalpartition`, `journaldecode`, `formmigration`) and their multi-file journal replay proofs were retired after Kander moved per-project persistence to a single transactional SQLite store (`project.sqlite` in WAL mode). Cross-record atomicity and crash recovery are now provided directly by SQLite `BEGIN IMMEDIATE` transactions (external TCB class 3). Offline v2-beta-to-SQLite migration remains available through `kander server maintain`, and legacy v1 import snapshot scanning runs directly in `internal/board/import_snapshot.go`.

## Card Lifecycle, Execution Ownership, and Server Claims (M1, M2)

The move transaction uses `CompletionEvidence` for its owner, explicit result,
decision, duplicate target requirement and final stored result. An omitted
result preserves the field of a legacy card. The final check reads that field
after any metadata update. A move from `done` to `archived`, for example,
accepts only `completed` as an explicit result, while an inherited `wontfix`
satisfies the existing archived-column check. Go parses the card and validates
the spelling of a required duplicate task ID. The cancellation path in
`WorkflowRecords.archiveWrite` uses the same result and decision guards.
`explicit_result_matrix` and `stored_result_matrix` cover the recognized
wire values and the projection for unknown strings. The board move tests
also check error precedence and the stored revision after refusal.

Three machines replace the hand-written decisions of card columns, contract freezing, member exclusion, the execution ledger, and the v2 server claim record:

| Machine | Definition | Kernel | Scope |
| --- | --- | --- | --- |
| `cardlifecycle` | `Machines/CardLifecycle.lean` | `internal/statemachine/cardlifecycle` | One card: its column, whether its contract is frozen, its `CONTRACT_DECISIONS` records, and its member exclusion |
| `executionledger` | `Machines/ExecutionLedger.lean` | `internal/statemachine/executionledger` | One card's execution ledger: the kind and status of the current record, the record position, the transition count, the card revision, the claim lines, and the revision of the current record |
| `serverclaim` | `Machines/ServerClaim.lean` | `internal/statemachine/serverclaim` | One task's claim record on the v2 server: whether the card is in `working` or `review`, the status, the generation, and whether the lease has not expired |

The card kernel checks column transitions and contract changes. The execution ledger checks revisions and stale writes. The claim kernel checks holder identity, generation and lease decisions.

`kander pick` is the move into `todo`, so `move` covers it. Lease expiry and a pending record of an earlier binary are environment events with no timing assumption. The ledger's `relocate` and `write` events describe the moves and card writes that change no execution fact; they keep the revision of the projection exact, and the refinement tests step them, while the production decision of those moves is the `cardlifecycle` transition table.

Proofs, for every parameter value:

| Theorem | Statement |
| --- | --- |
| `CardLifecycle.move_accepted_iff`, `pick_accepted_iff` | (1) An ordinary move, and a pick, is accepted exactly when its source and target columns are a row of the transition table |
| `CardLifecycle.rollback_spec` | A start rollback returns the working card to todo when the caller owns the transition. |
| `ServerClaim.holder_unique`, `reachable_valid_held` | (3) `requireHolder` accepts only the current generation and its token on an active record, whatever the lease clock says, so at most one execution holds a task; a valid claim belongs to a card in `working` or `review` |
| `ServerClaim.gen_monotone` | (4) No accepted event lowers the generation; a takeover raises it by one |
| `ServerClaim.stale_holder_refused`, `stale_terminate_refused`, `stale_takeover_refused`; `ExecutionLedger.stale_revision_refused`, `unresolve_stale`, `stale_fence_refused` | (5) A holder write of another generation, a termination whose token belongs to an older generation while a claim is valid, and a takeover that observed another generation are refused; a revision-checked ledger write (claim, start, reclaim, recovery, move, write, rollback, window restore) at another revision, an unresolve older than the record, and a fenced write (confirm, unresolve, adopt, takeover, rollback, field) of another record are refused. Refused events leave the state unchanged (`run_refused_unchanged`) |
| `CardLifecycle.frozen_change`, `reachable_frozen_change`, `decisions_only_update` | (6) Once a card left `backlog`, an update that changes a frozen field only ticks acceptance items in `working` or `review`, or carries a decision and adds one `CONTRACT_DECISIONS` record; no other event changes the record count |
| `CardLifecycle.reachable_inv`, `ExecutionLedger.reachable_inv`, `ServerClaim.reachable_inv` | (7) The invariants hold in every reachable state: a card outside `backlog` is frozen, an excluded member is in `archived` or `trash`; a ledger card in `backlog` or `todo` has no record that owns it, only a start or a takeover is pending, and claim lines never outnumber records; a valid claim is on a claimed card and a record exists exactly when its generation is positive |

Theorem (5) states the behavior of v2 as it is (contract decisions of 2026-11-14 on `20261114-formal-card-lifecycle-task`): a termination needs no holder proof once the record is not active (since 2026-11-17 a lapsed record still refuses another execution's termination), a termination with the current token and a generation header of another generation passes as `lease_invalid`, and the fenced ledger entrances never compare the card revision, so a fast executor's own updates do not fail its launcher's confirmation.

The shells are `internal/board/lifecycle_kernel.go`, `internal/board/execution_kernel.go`, and `internal/server/claim_kernel.go`. They project the card (column, `contract_frozen` of the version record, decision records, exclusion record), the ledger (current record, chain, revision, claim lines), and the claim record (status, generation, the server clock against `ExpiresAt`) into kernel states; map claim headers to the generation the header and the token belong to (the token is still compared by hash in constant time); step the kernels; persist what they accept; and select the existing error for a refused event in the order the entrance has always checked. Five projection rules matter: history before the first stored ledger link never holds a card in `backlog` or `todo`, as before; the handoff link of an old takeover, which the first write after it stores, counts in the transition count before it is stored; because the kernel parameters are `uint32` and its decisions only compare these values with each other and add or subtract one, an operation fixes a shift from the state before it (a generation, record position, transition count, or claim count from 2^31 on projects to 1; a card revision from 2^31 on keeps the 2^30 revisions below it in order, and an older one projects to 0) and maps the state, the event arguments, and the result with that same shift, so values up to the last `uint64` keep their decisions and the refinement equation; the archive cleanup (M14) removes an archived card's exclusion record after its move commits, so the exclusion flag of an archived card is not projected; `RecordExecutionBranch` writes no ledger link and stays outside the kernel. One unreachable call is now refused: a rollback of a takeover attempt into `todo`, which no caller makes.

`internal/board/lifecycle_start_reclaim_test.go`, `internal/server/claim_kernel_test.go`, and `internal/server/reclaim_test.go` drive every entrance that runs a kernel on a temporary board or server and assert `projection(after) = Step(projection(before), event)`, or for a refused entrance an error, a kernel refusal, and an unchanged projection; each theorem has at least one refused scenario there.

The differential vectors use explicit alphabets: `cardlifecycle` and `serverclaim` replay every sequence of depth 5, `executionledger` of depth 4, because its 30 events would make depth 5 walk about 24 million sequences.

## Review Run Execution and Publication (M6)

One machine replaces the hand-written acceptance and refusal decisions of a review run: its preparation, the phase updates the driver makes, the input artifacts, the finalization, and the per-card publication.

| Machine | Definition | Kernel | Scope |
| --- | --- | --- | --- |
| `reviewrun` | `Machines/ReviewRun.lean` | `internal/statemachine/reviewrun` | One run as seen by one member: the phase, the launch status, the execution result, whether the exit code is 0, the three input artifacts, the originals, and the member's `published`, `skipped`, and `abandoned` flags |

The machine has no parameter and all fields are scalars, so one instance describes one run for one member. The run-level fields are the same in the instance of every member; the shell steps a run-level event on one representative and a publication event on the member's own instance. `phase`, `launch`, and `exec` are the persisted strings of `ReviewRun`; a string that is not one of the persisted values projects to `other`. `UpdateReviewRun` accepts only the five valid non-terminal phases (`prepared`, `launching`, `running`, `collecting`, `cleaning`), rejecting `none`, `finalized`, and `other`, so a run reaches `finalized` only through `finalize` with written originals.

Preparation checks frozen run material, task identity, role and the batch binding. The driver updates the phase, stores prompt, contract and runtime originals, and finalizes the run before publication. A retry must match the stored request.

Proofs, for every run and member:

| Theorem | Statement |
| --- | --- |
| `ReviewRun.update_refused_finalized`, `update_refused_finalized_target`, `update_refused_invalid_phase`, `finalize_refused_finalized`, `finalized_frozen`, `archive_sequences_accepted` | (1) `update` and `finalize` refuse a finalized run; `update` also refuses `none`, `finalized`, and `other` as target phases (accepting only `prepared`, `launching`, `running`, `collecting`, and `cleaning`); and no accepted event changes a finalized run's phase, launch status, execution result, exit code, input artifacts, or originals. The kernel accepts every call sequence of the `archiveExecution` driver (prepared, launching, running, finalize; a launch failure that finalizes from launching with the launch status not started; a failure before the launch, such as a private runtime directory that cannot be created, which finalizes from prepared as not started; the recovery that finalizes an unfinished run as interrupted from prepared, launching, and running; and an ok run whose report is invalid) |
| `ReviewRun.finalize_ok`, `reachable_ok_facts` | (2) A finalization that leaves the run `ok` had launch status `started`, exit code 0, and a non-empty report, and a reachable run with originals that is `ok` has launch status `started` and exit code 0 |
| `ReviewRun.store_only_prepared`, `artifacts_only_prepared`, `originals_only_finalize` | (3) An input artifact is stored only while the run is `prepared` (the same bytes pass again, other bytes are refused); the originals are written only by an accepted finalization of a run that was not finalized |
| `ReviewRun.retry_spec`, `retry_refused`, `create_refused`, `input_conflict_refused` | (4) A retry changes nothing and is accepted only for an existing run whose frozen input, batch, and requirements hold; a new run needs that no run exists; a different frozen input is refused by every event that carries it |
| `ReviewRun.stage_spec`, `skip_spec`, `publish_once` | (5) A member takes a copy, the manifest, and the index line exactly when `stage` is accepted, and then it was not published, not skipped, and not excluded; a member that left is published and skipped without a copy; a published member is neither staged nor skipped again |
| `ReviewRun.publish_needs_finalized`, `reachable_published_finalized` | (6) Only a finalized run stages, skips, verifies, or passes a member; a published member belongs to a finalized run, and a skipped member is published |
| `ReviewRun.published_frozen`, `skipped_only_abandon`, `abandoned_frozen` | (7) On a reachable run: once a member holds a copy (published and not skipped) no accepted event changes its instance; a skipped member is changed only by `abandon`, and then only its `abandoned` flag; once a member is abandoned no accepted event changes its instance. The statements hold only on reachable states, as `published_frozen` did: in an unreachable state with a skip and no publication, `abandon` also changes `published`. So once every member holds a copy the run no longer changes, and a run whose members are all published or skipped changes only through `abandon`. That consequence on the run needs three behaviors of the shell: it computes the fact `live`; it steps the event on the instance of every member of the run and writes only when every one accepts; and no live member is a skipped member, because only a member that left the batch is skipped before an abandon (`stageReviewRunCard` writes `SkippedMembers` only for an excluded member), so a run whose members are all skipped has no live member and `live` is false |
| `ReviewRun.reachable_inv`, `reachable_finalized_iff_originals`, `reachable_abandoned_settled` | (8) In every reachable state: a run that does not exist is the initial state, a skipped member is published, a published member belongs to a finalized run, a run is finalized if and only if its originals exist (`phase = finalized ↔ originals`), an `ok` run with originals has launch status `started` and exit code 0, and an abandoned member is skipped (so published, and its run finalized) |
| `ReviewRun.abandon_spec`, `abandon_refused`, `abandoned_terminal`, `abandoned_not_consumable` | (9) A member takes an abandon only when its run is finalized, it holds no copy (not published, or published and skipped), the run is not abandoned, and the seven facts hold; it is then published, skipped, and abandoned and nothing else changes. Otherwise the abandon is refused and the state stays. Once a run is abandoned `retry`, `stage`, `skip`, `passSkipped`, `verify`, and `abandon` are refused, and the query `consumable` is false |

Known differences from the statement of the theorems, kept so that the production behavior does not change:

- An abandoned run keeps its originals and its control record on the server. It is not part of `superseded_runs`, which retires a published run with its findings; an abandoned run was never read by any assignment, interpretation, or author record, because every consumer first requires the publication to be complete.

The shell is `internal/board/review_run_kernel.go`, with the entrances in `reviews.go` (`PrepareReviewRunWithTransaction`, `UpdateReviewRunWithTransaction`, `StoreReviewArtifactWithTransaction`, `FinalizeReviewRunWithTransaction`, `ReviewPublicationComplete`, `ReadReviewOriginal`), `review_publication.go` (`PublishReviewRun`, `PublishReviewRunAtomic`, `stageReviewRunCard`), `review_abandon.go` (`AbandonReviewRunWithTransaction`, and the filter `withoutAbandonedRuns` and the query `reviewRunAbandoned` that every reader of a run's conclusion, findings, or chain uses), and `review_upload.go` (`FinalizeUploadedReview`, through the finalization). `UpdateReviewRunWithTransaction` and `FinalizeReviewRunWithTransaction` refuse any caller modification of protected publication fields (`Published`, `SkippedMembers`, `MemberCycles` including nil-vs-empty semantics, `Abandonment`) and immutable metadata (`Schema`, `KanderVersion`, `SemanticStatus`, `CreatedAt`, plus `Hashes`, `FinishedAt`, and `DurationMS` on `UpdateReviewRunWithTransaction`) and advance only the allowed execution fields on top of the stored `old` record; `UpdateReviewRunWithTransaction` rejects `none`, `finalized`, and unknown phase strings via the hardened kernel so `finalized ↔ originals` and theorems (5) and (7)–(9) have no bypass on board entrances. `internal/server/review_runtime.go` calls these entrances; the `abandon` action of `internal/server/review_actions.go` calls the new one and needs no writer credential. Projection rules are listed in the header of `review_run_kernel.go`. `internal/board/review_run_kernel_entrance_test.go` drives each entrance on a temporary board and asserts `projection(after) = Step(projection(before), event)` per member, or for a refused entrance an error, a kernel refusal, and an unchanged projection, plus negative controls for forged protected fields and invalid/`finalized` phase updates (`TestReviewRunEntrancesRefuseForgedProtectedFields`); `internal/review/abandon_command_entry_test.go` runs the real execution path (`archiveInvocation`, `executeReview`, and the replay through `recover`) with a recording store and asserts that the calls it makes are the sequences of theorem (1), so a deleted or reordered phase update fails it. The differential vectors use an explicit alphabet of 50 events at depth 4 (2,400 state-event rows, 1,324,854 bytes, 6,377,550 replayed steps; `update` events targeting `finalized` and `other` remain in the alphabet as refused negative-control vectors).

## Review Finding Sources, Assignment, and Author Records (M7, M8)

Two machines replace the hand-written decisions about where the findings of a run come from, how they are assigned, and which author records a card accepts. One machine cannot hold both: a run with no findings has no (finding, card) pair, so the run-level facts and the pair-level facts are separate instances.

| Machine | Definition | Kernel | Scope |
| --- | --- | --- | --- |
| `reviewfindings` | `Machines/ReviewFindings.lean` | `internal/statemachine/reviewfindings` | One run: its schema (`legacy` for 0 or less, `report` for 1 and the other positive values, `receiver` for 2), whether its report is structured or holds the block marker, whether an interpretation or a legacy mapping is stored, whether the assignment exists, and whether the batch is closed |
| `reviewdisposition` | `Machines/ReviewDisposition.lean` | `internal/statemachine/reviewdisposition` | One finding and one card: whether the assignment gives the finding to the card, whether the ledger holds a record for the pair, and whether the batch is closed |

The machines share no state. The shell passes the run-level facts to a pair event as Boolean arguments (`ledger`: the assignment exists; `available`: the findings of the run can be obtained). Neither machine has a parameter, and every field is a scalar, so the proofs hold for every number of findings, members, and records: those numbers only enter through the Boolean facts the shell computes from the persisted records (`covers`, `members`, `active`, `owners`, `lineage`, `same`, `dup`, `ref`).

`reviewfindings` has the events `open` (the run is read in once, for a consumable run; a structured report holds the block marker), `close` (the batch closes), `interpret` (`InterpretReviewWithTransaction`), `mapLegacy` (`MapLegacyReviewWithTransaction`), and `assign` (`AssignReviewFindingsWithTransaction`). Its queries are `available` (the findings can be obtained: a receiver run has an interpretation or a parsable report, a report run a parsable report, a legacy run a parsable report or a mapping), `pending` (a receiver run with neither: `ReviewNeedsInterpretation`), `writable` (read in and not closed: `reviewRunForMutation`), `interpWritable`, and `legacySchema`.

`reviewdisposition` has the chain events `assign` (the pair is assigned), `close`, `submit` (an author record that is not a withdrawal: `SubmitReviewDispositionWithTransaction`, `appendDisposition`, `validateDisposition`, and the replay of `readDispositionLedger`), and `withdraw` (`withdrawReviewFinding`, `requireWithdrawalBinding`). `status` is the persisted status string (`other` is any string outside the seven values); `gate` is whether the tier of the finding is `blocking`, `high`, or `medium`; `security` is whether the role of the run is `Security`, `CSA`, or `Hacker`. `dup` relates the presented record to the ledger (no record with its identifier, an identical record, a different one) and `ref` relates its `previous_record_id` to the chain (empty, the last record, another record). The identifier scan, the chain, and the withdrawal binding are computed by the shell and decided by the kernel. For `resolve_batch`, [ReviewResolution](../formal/KanderFormal/Proofs/ReviewResolution.lean) proves the six read-only checks preserve the pair. `resolveReference` and `resolveCovered` require each known finding exactly once. `resolution_iff` combines `resolveDecision`, `resolveStatus`, `resolveEvidence` and `resolveOrder`. A must-fix finding may be fixed or rejected with a decision. Only other findings may be deferred. Every finding needs a basis. Only a fix carries a commit and verification, and its commit must differ from the reviewed commit.

The shell passes what it computes and the kernel does not: the report hash, the text validation of an interpretation, a mapping, and an author record, the lineage of the findings, the recorded content and the stored copies, the execution authorization and the card revision, the fix and waiver evidence, and the time check of a historical `timed-out` waiver. The append path also requires a new waiver to use `accepted-risk` and omit legacy timestamps. A same-record replay returns before this new-record check. The shell returns the first failure in the order the entrance checks these facts; the kernel decides what depends on the state of the run or of the pair. Where the entrance has to name which state-dependent check failed, it asks the kernel with every other fact holding (a probe) and returns the error of the check the kernel refuses. The facts that the entrance computes before the report is read (the provenance of an assignment) go to the kernel as true.

Proofs, for every run, finding, and card:

| Theorem | Statement |
| --- | --- |
| `ReviewFindings.interpret_refused_schema`, `mapLegacy_refused_schema`, `mapLegacy_refused_fenced`, `interpret_refused_structured`, `reachable_structured_no_source`, `reachable_one_source` | (1) A run has at most one source and only the one its schema allows: an interpretation only for a receiver run whose report is not structured, a legacy mapping only for a legacy run whose report holds no block marker; a schema 0 report takes no interpretation, a schema 2 report no legacy mapping, a structured report neither |
| `ReviewFindings.interpret_spec`, `mapLegacy_spec`, `interpret_replay`, `interpret_conflict`, `mapLegacy_replay`, `mapLegacy_conflict`, `assign_replay`, `assign_conflict`, `written_frozen` | (2) A written interpretation, legacy mapping, or assignment never changes: while the batch is open the same record again is accepted and changes nothing (an assignment after its owners are frozen again from the current cards), and a different record is refused; no accepted event clears a source, the assignment, or the closing |
| `ReviewFindings.assign_refused_unavailable`, `assign_refused_pending`, `reachable_pending_unassigned`; `ReviewDisposition.submit_refused_no_findings`, `withdraw_refused_no_findings` | (3) A run whose findings are not available (a receiver run waiting for its interpretation among them) takes no assignment, so it has none, and a record needs the assignment and the findings |
| `ReviewFindings.assign_spec`, `assign_refused_coverage`, `assign_refused_foreign`, `assign_refused_excluded` | (4) An accepted assignment covers every finding, gives findings only to run members, gives none to an excluded member, and gives every assigned card an owner |
| `ReviewDisposition.submit_spec`, `submit_refused_unassigned`, `submit_refused_gate_deferred`, `submit_refused_nongate`, `submit_refused_waiver_role`, `submit_refused_other_status`, `reachable_chain_assigned` | (5) A record is accepted only for a card the finding is assigned to; a gate finding cannot be deferred; a finding below the gate takes only `fixed`, `deferred`, or `rejected`; a waiver is for a security role; a status outside the seven values is refused; a pair has records only when it is assigned |
| `ReviewDisposition.submit_chain_spec`, `withdraw_chain_spec`, `submit_stale_predecessor`, `submit_replay`, `submit_conflict`, `withdraw_conflict`, `submit_same_needs_chain` | (6) The records of a pair form a chain: a new record names the last record (or nothing for an empty chain), otherwise it is refused; the same record again is accepted and changes nothing; a different record with a stored identifier is refused |
| `ReviewDisposition.submit_refuses_withdrawn`, `withdraw_spec`, `withdraw_refused_not_excluded`, `withdraw_refused_unnamed`, `withdraw_refused_unassigned` | (7) A withdrawal is accepted only for an excluded member and names its current exclusion; `submit` never writes the status `withdrawn` |
| `ReviewFindings.closed_writes_refused`, `interpret_closed`; `ReviewDisposition.closed_refused` | (8) Once the batch is closed no legacy mapping, assignment, author record, or withdrawal is accepted; an interpretation only as the replay of the stored one, which changes nothing (`InterpretReviewWithTransaction` compares with the stored interpretation before it checks the closing) |
| `ReviewFindings.reachable_inv`, `ReviewDisposition.reachable_inv` | (9) In every reachable state: a run that was not read in is the initial state, a structured report holds the block marker, an interpretation or a legacy mapping belongs to its schema and report, an assignment belongs to a run whose findings are available, a closed batch belongs to a run that was read in; a pair has records only when it is assigned |

Behavior the theorems state and the code already had, recorded so that no later card changes it by accident:

- `InterpretReviewWithTransaction` reads the stored interpretation before it checks that the batch is open, so the same interpretation again is accepted after the batch closes; the other three entrances and the withdrawal check the batch first.
- `validateInterpretation` and `validateLegacyMap` keep their schema and block-marker terms: they also validate stored records on every read, so they stay text validations. The kernel decides the same rules from the state of the run and agrees by construction.
- The pair projection takes `closed` as false, because `reviewRunForMutation` refuses a closed batch before the pair is read; the closing is decided by `reviewfindings.Writable` there and proved for both machines.
- `receiverFindings` is folded into `loadReviewFindings`, which reads the report original, the interpretation of a receiver run, and the legacy mapping of a legacy run whose report does not parse, and projects them; `runFindings` and `ReviewNeedsInterpretation` ask the kernel for `available` and `pending`.

The shell is `internal/board/review_findings_kernel.go` (projection, the loader, and the event constructors) with the entrances in `review_interpretation.go` (`InterpretReviewWithTransaction`, `ReviewNeedsInterpretation`) and `review_disposition.go` (`runFindings`, `reviewRunForMutation`, `MapLegacyReviewWithTransaction`, `AssignReviewFindingsWithTransaction`, `SubmitReviewDispositionWithTransaction`, `appendDisposition`, `validateDisposition`, `withdrawReviewFinding`, `requireWithdrawalBinding`, `readDispositionLedger`). `internal/server/review_actions.go` and `review_evidence.go` call these entrances and are not changed here. Projection rules are listed in the header of `review_findings_kernel.go`. `review_disposition_findings_kernel_test.go` drives each entrance on a temporary board and asserts `projection(after) = Step(projection(before), event)`, or for a refused entrance an error, a kernel refusal of the same event, and an unchanged projection. The differential vectors use explicit alphabets of 27 events (`reviewfindings`) and 47 events (`reviewdisposition`) at depth 4. Another 246 one-step traces cover every argument tuple of the six resolution checks. [The resolution entrance](../internal/board/review_batch_resolution.go) obtains findings through `reviewfindings.Available` before checking dispositions. [Negative controls](../internal/board/review_batch_resolution_test.go) exercise refusal, evidence projection and preservation of the existing chain.

## Server Requests and Deliveries (D2)

[ServerRequest](../formal/KanderFormal/Proofs/ServerRequest.lean) governs request creation, answer revisions and supersession. The service accepts notes, review requests and stop requests. It rejects obsolete request payloads. The [request invariant](../formal/KanderFormal/Proofs/ServerRequestInvariant.lean) proves that every reachable request has `prop = false` and `prev = 0`. The creation gate refuses either a legacy proposal flag or a nonzero bound revision. Existing historical records can still be projected for validation. The generated differential tests cover 390 state-event pairs, including rejected creation attempts. Generation replacement supersedes active requests in the claim transaction. The [worker proofs](formal-verification-worker-client.md) cover answer recovery and delivery.

[ServerDelivery](../formal/KanderFormal/Proofs/ServerDelivery.lean) checks the publishing execution, card revision and generation. The shell validates the repository, commit and evidence material. A historical delivery remains readable. The [service adapter](../internal/server/deliveries.go) guards the write with the current claim.

## Issue Results (D3)

Three machines replace the hand-written accept and refuse decisions of the issue result store (`ResultStore`, `internal/issue/result_*.go`) and of the central result record of the v2 server (`issue-results/<hash>.json`, `internal/server/issue_results.go`):

| Machine | Definition | Kernel | Scope |
| --- | --- | --- | --- |
| `issueresult` | `Machines/IssueResult.lean` | `internal/statemachine/issueresult` | One result record of a store and the facts about the store around it: the record's status, the number of `uncertain` records of the whole store, whether the store knows the numeric issue identity, whether the record is fully resolved and has only `met` outcomes, whether it has a positive comment ID, its numbers of failures and close decisions, and nine identity witnesses (below) |
| `issueresultdecision` | `Machines/IssueResultDecision.lean` | `internal/statemachine/issueresultdecision` | One close decision (its status; a refusal is `declined`, every other status belongs to a consent; the identity of its state version, decision, and user reference) and the accumulator of the scan that `DecideResult` makes over the earlier decisions |
| `issueresultsave` | `Machines/IssueResultSave.lean` | `internal/statemachine/issueresultsave` | The revision of the central result record |

The record kernel works on one record, so a statement about it holds for every record of a store of any size: the records of a store depend on each other only through the number of `uncertain` ones and the issue identity, and the kernel has both as state. The events `otherIntent` and `otherSettle` describe the same events on another record. The text of a record (body, author, comment ID, work digest, evidence version, members, commits, verification evidence, failure and decision text) and the version hash are never modeled. A validator passes the shell's comparisons of two stores as Boolean arguments (`identSame`, `prefixF`, `identical`, `checksSame`, `workSame`, `versionOk`, `found`). For the client entrances the record carries identity witnesses, abstract identities that the shell assigns from a table within one operation (two values have the same identity exactly when they are equal, never a digest of them): `bod` (body and author), `cid` (remote comment, 0 without one), `chk` (verification evidence), `wk` (the work set the record was assessed against), `cw` (the current work set, written by `read`), `fh` and `fp` (the failure log, and the log before its last append), and `sound` (positive author, known outcomes, the version its assessment computes); a decision has `did` (state version, decision, user reference). Only the events that write a text write its identity, so the comparison facts of a save are read off the records before and after it instead of being assumed. The decision machine does not hold the list of decisions either: a scan is a fold, the shell visits the decisions of the record in order, and the kernel's `visit` event decides what each one does to the accumulator, so a statement about the scan holds for a record with any number of decisions.

The events of `issueresult` are `read` (`readResult`: the remote identity and state are valid, and the store's issue identity is the remote's or unknown), `reconcile` (`InspectResult` finds the comment of an `uncertain` record), `reassess`, `intent`, `equivalent`, `publish`, `reject` (the steps of `ApplyResult`), `decide`, `keep`, `failClose` (the steps of `DecideResult`), and the two events of another record. Five check events change nothing: `update` and `idKeep` (`ValidateResultStoreUpdate`, one record of the old store and the facts of the new one), `work` (`ValidateResultStoreWork`, one record of the new store), `valid` and `issueNeeded` (`ValidateResultStore`). The events of `issueresultdecision` are `appendNo`, `appendYes`, `closeDone`, `closeRejected`, `reconcile`, `visit`, and the checks `settle` and `valid`; those of `issueresultsave` are `read` (a stored record has a revision), `save`, and `replay` (the idempotent replay of a completed request).

Proofs, for every counter bound and revision bound:

| Theorem | Statement |
| --- | --- |
| `IssueResult.update_append_only`, `update_refused_removed`, `update_refused_failures`, `update_refused_prefix`, `update_refused_decisions`, `idKeep_spec`, `idKeep_refused`; `IssueResultDecision.settle_absent_refused`, `settle_identity_refused` | (1) The history only grows: the update relation refuses a record that is missing from the new store, failures that are fewer or are not an extension of the old ones, fewer close decisions, a decision of the old store that is missing or has another state version, decision, or user reference, and a known issue identity that changed. `valid_spec`, `valid_refused`, `issueNeeded_spec` state which new stores are structurally valid |
| `IssueResult.status_flow`, `published_frozen`, `rejected_only_replaced`, `update_published_frozen`, `update_uncertain_any`, `update_rejected_spec`, `update_refused_regress`, `update_refused_identity`, `work_rejected_only` | (2) A `published` or `equivalent` record never changes status, body, author, or comment; an `uncertain` record may become any valid status, including `uncertain` with other assessment fields; a `rejected` record stays exactly as it is or is replaced by a new record; the status of a record starts as `uncertain` or `equivalent` (from none or `rejected`) and moves only from `uncertain` to `published` or `rejected` |
| `IssueResult.work_spec`, `work_new_record`, `work_kept`, `work_refused_other_uncertain`, `work_refused_status`, `work_refused_work` | (3) A new record (absent or `rejected` in the old store, and not an unchanged `rejected` record) is `uncertain` or `equivalent`, no other record of the old store is `uncertain`, and it matches the current work set and the version of the current assessment; a record that is not new keeps its verification evidence |
| `IssueResultDecision.flow`, `settled_frozen`, `declined_only_new`, `append_spec`, `close_spec`, `settle_spec`, `settle_settled_refused`, `valid_spec`, `valid_refused` | (4) A decision starts `declined` (a refusal) or `uncertain` (a consent) and an `uncertain` consent becomes `closed`, `observed`, `superseded`, or `rejected`; a consent never becomes `declined`, and a settled decision never changes status; a decision of the old store keeps its identity and a settled status; a `yes` has the statuses of a consent and a `no` is `declined` |
| `IssueResult.apply_refused_uncertain`, `apply_refused_uncertain_record`, `intent_spec`, `intent_refused`, `equivalent_spec`, `reassess_spec`, `publish_spec`, `reject_spec`, `decide_spec`, `decide_refused`, `keep_spec`, `keep_decide_exclusive`, `failClose_spec`; `IssueResultDecision.scanAcc_first`, `scan_first_blocker`, `scan_open_iff`, `cls_uncertain`, `cls_declined`, `cls_consent`, `cls_other` | (5) `ApplyResult` writes nothing while any record is `uncertain`. `DecideResult` takes a decision only on a fully resolved `published` or `equivalent` record of the current work, only while the remote is open, and only when the scan blocks nothing; a closed remote, or a refusal that stands against a new refusal, returns the record and writes nothing. The scan is decided by the first earlier decision of the same state version that blocks, whatever follows it, for a list of any length: an `uncertain` decision blocks, a refusal blocks unless the user reconsiders (and then returns the record for a new refusal and refuses otherwise), a consent blocks unless it is `rejected` and the user reconsiders. The decision fields are validated after all of that |
| `IssueResult.reconcile_spec`, `reconcile_result`, `reconcile_refused`, `read_spec`, `read_result`, `read_refused`; `IssueResultDecision.reconcile_spec`, `reconcile_result`, `reconcile_refused_settled`; `IssueResult.client_update_ok`, `client_work_ok`, `reachable_client_save`, `props_valid`, `props_issueNeeded`, `read_idKeep_ok`; `IssueResultDecision.did_kept`, `client_settle_ok`, `props_valid` | (6) `InspectResult` makes an `uncertain` record `published` only when the complete remote observation has its comment, and an `uncertain` consent `observed` when the remote is closed or `superseded` when the state version changed; `readResult` writes the remote's issue identity into a store that has none. On a reachable state every save of these entrances satisfies the update and work relations, and the record it writes is structurally valid. The facts of the relations are derived from the transition: `updFacts` and `workFacts` read the record's presence, the identity of its body, author, and comment, the extension of its failure log, its verification evidence, its work set, and its soundness off the records before and after the event, and `settleFacts` and `validFacts` do the same for a decision; the theorems then show that the kernel's check events accept those facts |
| `IssueResultSave.save_spec`, `save_result`, `save_refused`, `save_ceiling`, `replay_keeps`, `read_spec`, `read_refused`, `rev_step` | (7) A save needs the current work digest, the stored revision as the expected one, room below the last `uint64`, both relations, and the transaction guard; it raises the revision by exactly one; a refused save and a replay leave the revision as it is; a stored record has a revision |
| (generic) `run_refused_unchanged` | (8) A refused event leaves the state unchanged |
| `IssueResult.reachable_inv`, `reachable_one_uncertain`, `reachable_uncertain_counted`, `reachable_issue_identity`, `reachable_comment`, `reachable_resolved_met`, `reachable_no_decision` | (9) In every reachable state: at most one record is `uncertain`, and the one under examination is that record when it is `uncertain`; a record has a store with a known issue identity; a `published` or `equivalent` record has a positive comment ID; a fully resolved record has only `met` outcomes; an `uncertain` or `rejected` record has no close decision |

"Reachable" means reachable from the initial state by the events of the client entrances and of the other records. A store that the server accepted from any client, or that a first adoption took from local history, is only structurally valid (`ValidateResultStore`, the update and the work relations); it may have records the entrances never write. Theorems (1) to (4) and (7) hold for any new store; theorems (5), (6), and (9) are about the stores the three client entrances produce.

Facts the proofs rest on and do not prove: the result version hash is injective, so one version fixes a record's outcomes and `FullyResolved` (a reassessment does not change them); the remote returns positive comment and author IDs (a record that gets a remote comment has a positive comment ID); an identity is the position of the exact value in a per-operation table (`identities` in `internal/issue/result_kernel.go`), so two values have the same identity exactly when they are equal; the proofs treat identities as abstract, and this property of the table is what connects them to the comparisons of the records, so the refinement tests assert the equivalence in both directions and a regression test covers the 32-bit digest collision that the first version had; each save of an entrance appends at most one failure to a record's log, so the log is a prefix check of one step; the universal quantification over the records and decisions of a store is the shell's loop, one kernel question per record or decision, and the original validators are kept in `internal/issue/issue_misc_test.go` as the oracle of a differential test; M13 and M14 as before.

Behavior the theorems state and the code already had, recorded so that no later card changes it by accident:

- `ValidateResultStoreUpdate`, `ValidateResultStoreWork`, and `ValidateResultStore` walk a Go map, so for a store with several violations the error that comes back is the one of whichever record the walk reaches first; for one violation it is always the same. The kernels decide each record; the order of the checks of one record is the order the functions always had.
- `ApplyResult` reassesses a record that is not `rejected` and has the same version without changing its status, body, or comment: the digest, evidence version, resolution flag, and resolution evidence are rewritten, and none of them is kernel state.
- The scan of `DecideResult` takes the first blocker in the order of the stored decisions: a refusal stored before a rejected consent returns the record for a new refusal, and the same refusal after the rejected consent is refused. The decision fields are validated only after the scan.
- `saveIssueResult` checks the request's work digest before it reads the stored record, the revision after it, and the update and work relations after that; the transaction guard runs before the write and again after it, and the kernel decides each of them from the facts the shell computed.

The shell is `internal/issue/result_kernel.go` (projection, statuses, the per-record validators) with `result_store_validation.go` (`ValidateResultStore`, `ValidateResultStoreUpdate`, `ValidateResultStoreWork`), `result_store.go` (`readResult`), and `result_sync.go` (`InspectResult`, `ApplyResult`, `DecideResult`) in `internal/issue`, and `internal/server/issue_result_kernel.go` with `issue_results.go` (`readIssueResult`, `saveIssueResult`) in `internal/server`. The projection counts the `uncertain` records of the whole store and takes the issue identity from the store, so one record's kernel state is the same whichever record an entrance names. Each check asks the kernel with every other fact holding, so a request that fails several returns the error of the first, as before. The server maps a revision from 2^31 on to a kernel value that keeps equality and the step of one (`newIssueRevision`). `p.idempotent` (the receipts), `saveRemoteResult` (the client action log), `issueResultView`, `ReadResultStore`, `ReadResultWorkInTransaction`, `withResultStore`, `withRemoteResultStore`, and `issueResultInputs` stay hand-written: they read and persist, and their decisions are the ones of the entrances above.

`internal/issue/result_kernel_test.go` drives `InspectResult`, `ApplyResult`, and `DecideResult` on a temporary board with a fake provider and asserts, for every record of the store, that the projection after each save is the kernel step of the projection before it (the intent save and the outcome save of one entrance are compared separately), that every save satisfies the update and work relations, that the facts read off the projections of a record before and after a save are the comparisons the shell makes on the records, and that every refused entrance returns its error, leaves the store as it was, and is refused by the kernel; `internal/issue/issue_misc_test.go` compares the validators with the original functions on every single and paired mutation of a store, and checks that a fact read off the projections implies the comparison of the records; `internal/server/issue_result_kernel_test.go` runs the same sequence against a real server, checks every save before the server sees it, and drives the revision frames. The differential vectors use explicit alphabets of 60 events (`issueresult`), 37 events (`issueresultdecision`), both at depth 4, and 15 events (`issueresultsave`) at depth 5.

## Server Integration (D4)

[ServerIntegration](../formal/KanderFormal/Proofs/ServerIntegration.lean) protects the target lease with its execution, generation, revision, actor facts and observation ticket. A new integration claim requires a single task delivery. The service reads historical executions and receipts without granting new authority. A push records intent before the client advances the ref. Confirmation requires observation and containment evidence. Completion checks the receipt, plan and reviewed delivery.

The [target bridge](../formal/KanderFormal/Proofs/TargetRewriteBridge.lean) projects a confirmed target world to the push recovery model. The [workflow coverage tables](workflow-entry-coverage.md) identify the Go tests for reservation, renewal, release, confirmation, receipt reads and evidence cleanup.

## Lapsed Leases and Standing

[ServerClaim](../formal/KanderFormal/Proofs/ServerClaim.lean) distinguishes a lapsed observation from a new generation. A renewal checks the active generation and token. An accepted takeover raises the generation and fences a stale writer. [Production refinement](../formal/KanderFormal/Proofs/UnifiedWorkflowRefinement.lean) verifies the deadline boundary, renewal scope, rejection of stale credentials, and preservation of other tasks' lease deadlines.

## Start Orders

`startorder` (`formal/KanderFormal/Machines/StartOrder.lean`) decides the transitions of one start order of `internal/server/start_orders.go` ([Hosts and start orders](distributed-server.md#hosts-and-start-orders)). Its state is the status (`none`, `pending`, `accepted`, `started`, `failed`, `cancelled`, `expired`) and the bound generation, 0 while unbound. The shell projects every generation an event compares as the delivery kernel does: 0 stays 0, the generation of the operation maps to 1, any other to 2, with `maxGen` 2. The facts the shell judges are boolean arguments: `target` (the acting client is the order's target), `task` (the claim names the order's task), `due` (the acceptance window passed on the server clock), and `lost` (the target sent no heartbeat within the online window).

| Event | Guard | Effect |
| --- | --- | --- |
| `create` | none | pending |
| `accept(target)` | pending, target | accepted. The read-only `retryAccept` acknowledges only unbound accepted orders for the target. |
| `claim(target, task, gen)` | accepted, unbound, target, task, gen ≠ 0 | binds gen |
| `confirm(gen)`, `rollback(gen)`, `supersede(gen)` | accepted, bound to gen | started; failed; failed |
| `fail(target)` | accepted, unbound, target | failed |
| `cancel` | pending, or accepted and unbound | cancelled. The read-only `retryCancel` preserves the original reason and timestamp for unbound cancelled orders. |
| `expire(due)` | pending, due | expired |
| `hostLost(lost)` | accepted, unbound, lost | failed |
| `preempt` | pending or accepted, unbound | failed |

The theorems: a started, failed, cancelled, or expired order refuses every event (`terminal_stable`); a claim binds only an accepted, unbound order of its target and task (`claim_spec`, `claim_refused`), and a bound order keeps its generation through every step (`bind_once`); a step reaches `started` only as the confirmation of the bound generation, which is not zero (`started_only_confirm`); every open order has an event that makes it final (`pending_expires`, `unbound_host_lost`, `bound_ends`, and for reachable states `reachable_open_exit`); and the invariant (`reachable_inv`) keeps a pending, cancelled, or expired order unbound and a started one bound. The shell writes the order the kernel answers, stores the reason of a final state, and maps a refusal to `start_order_refused`; the claim, confirmation, rollback, takeover, release, termination, and recovery transactions stage the change in the same board transaction.

## Board Import

`boardimport` (`formal/KanderFormal/Machines/BoardImport.lean`) formalizes the v1 board import merge planner shared by offline `kander server import`, loopback `POST /api/v1/server/import`, and upload `POST /api/v1/projects/{name}/import`. Single-transaction SQLite `BEGIN IMMEDIATE` publication replaced the retired file-staging `importpublication` machine.

`boardimport` is a stateless decision table (`params := []`) whose transitions depend solely on event arguments, so `Registry.lean` registers exhaustive `depth := 1` differential vectors covering its complete input domain (`Alphabets/BoardImport.lean`: 184 steps).

| Machine | Shell entry | Lean proofs |
| --- | --- | --- |
| `boardimport` | `checkImportRecordLayout` and `planSQLiteImport` (`internal/server/import_merge.go`, `import_merge_kernel.go`) | `Proofs/BoardImportModel.lean` and `Proofs/BoardImport.lean` prove `wellTyped`, `SafetyCert`, per-event specs, and arbitrary-finite graph closure properties: `closure_step_inflationary`, `closure_step_monotone`, `closure_terminates_in_n_steps`, `closure_fixedpoint_complete`, arbitrary per-round schedule convergence and confluence (`directStateWith_eq_directState`, `closure_arbitrary_schedule_confluence` matching Go map iteration), `shared_evidence_never_copied_with_blocked_owner`, `strict_mode_no_conflict_writes`, `skip_mode_preserves_target_and_isolates_conflicts`, dual-flag `identical && blocked` semantics (`identical_with_different_record_semantics`), and negative controls. |

Shell-to-kernel refinement, multi-hop transitive closure, dual-flag `identical && blocked`, and negative controls are checked in `internal/server/import_kernel_test.go` and `internal/server/import_merge_test.go`.

**External TCB assumptions.** The proofs assume SQLite ACID transaction durability, SHA-256 tree-digest collision resistance (`snapshotTree`), accurate source scanning and owner extraction (`scanImportTree`, `importRecordOwners`, `board.InspectImportCards`), exclusive project/data-directory locks during import, and no concurrent external mutation of the project directories while the lock is held.

## Host Registry

`hostregistry` (`formal/KanderFormal/Machines/HostRegistry.lean`, proofs in `Proofs/HostRegistrySteps.lean` and `Proofs/HostRegistry.lean`, alphabet in `Alphabets/HostRegistry.lean`) decides host heartbeat registration, cross-client hostname exclusivity, strict `< api.HostOnlineWindow` pruning and view rendering, replaced-worker `api.ConflictClientID` detection, bounded deterministic eviction (`maxRecentWorkers = 8`), and write-failure rollback for `internal/server/hosts.go` and `internal/server/host_kernel.go`.

| Event | Guard | Effect |
| --- | --- | --- |
| `beginHeartbeat(nameUsedByOther, sameWorker, inPrunedRecent, prunedCount)` | `idle`, `!nameUsedByOther`, unregistered consistency, `inPrunedRecent ⇒ prunedCount ≥ 1 ∨ maxRecent = 0` | Enters `pendingWrite`, saves rollback fields, sets `conflictTriggered = found ∧ inPrunedRecent ∧ ¬sameWorker`, updates `conflictActive` and bounded `recentCount ≤ maxRecent` |
| `commitWrite` | `pendingWrite` | Returns to `idle`, commits staged record, clears transient rollback/trigger fields |
| `rollbackWrite` | `pendingWrite` | Returns to `idle`, restores exact pre-heartbeat `found`, `conflictActive`, and `recentCount` |
| `pruneEntry(elapsedLtWindow)` | `elapsedLtWindow` (`now.Sub(at) < HostOnlineWindow`) | Accepts entries strictly within the window; drops entries at `≥ HostOnlineWindow` |
| `evictOrder(timeCmp, idLt)` | `timeCmp = lt ∨ (timeCmp = eq ∧ idLt)` | Strict total eviction order `(lastHeartbeat, workerID)` independent of Go map iteration order |
| `viewStatus(lastLtWindow, conflictPresent, conflictLtWindow)` | `idle` | Sets `viewOnline = lastLtWindow` and `viewConflict = conflictPresent ∧ conflictLtWindow` |

Audited theorems (depth 4 differential vectors across `maxRecent ∈ {1, 2, 3}`): `wellTyped`, `init`/`step_inv`/`reachable_inv`, `name_conflict_refused_unchanged`, `replaced_worker_conflict_iff` (with `same_worker_no_new_conflict`, `new_worker_no_new_conflict`, `unregistered_no_new_conflict`), `recent_count_le_maxRecent`, `rollback_restores_exact_prestate`, `prune_entry_strict_window`, `prune_entry_at_exact_window_drops`, `view_status_strict_window`, `evictLt_iff`, `evict_order_strict_total`, `evict_order_unique_min`, the multi-host registry theorems `registry_name_conflict_unchanged`, `registry_write_failure_exact_rollback` (restoring or deleting the staged record by `rollbackWrite`'s `found` bit), `registry_commit_recent_matches_kernel` (untruncated post-write length equals kernel `recentCount ≤ maxRecent`), `registry_host_name_unique`, and `registry_recent_bounded`, plus negative controls `neg_control_drop_name_conflict_guard`, `neg_control_drop_same_worker_guard`, and `neg_control_le_window_boundary`. Go shell-to-kernel refinement (including crossing `maxRecentWorkers = 8` via real heartbeats), `writeHostsLocked` rollback, `HostOnlineWindow` boundary, same-timestamp eviction, and negative-control tests live in `internal/server/hosts_kernel_test.go`.

**External TCB assumptions:** the Lean 4 kernel and three standard axioms (`propext`, `Classical.choice`, `Quot.sound`); generator differential compensation at `depth = 4`; Go mutex serialization (`s.hosts.mu`) and atomic `hosts.json` persistence (`writeJSON`); monotonic server clock (`s.now()`) and valid decoded `api.HostHeartbeat` inputs.

## Issue Import

`issueimport` (`formal/KanderFormal/Machines/IssueImport.lean`, proofs in `Proofs/IssueImport.lean`, alphabet in `Alphabets/IssueImport.lean`) decides canonical `SourceKey` (`github://host/owner/name/issues/N`) identity validation, read-only fast-path index reuse (`Import` and server-bound `ImportRemote`), cross-`SchemaVersion` board scanning with fail-closed corrupt, missing-`source_key`, or unreadable attachment refusal (`findImportedCard`), and deterministic reuse vs `canonical` → `alternative` → `board.task_already_exists` selection (`PublishImport`, `board.importTask` / `importTaskID`) across `internal/issue/import.go`, `internal/issue/remote.go`, `internal/board/import.go`, and `internal/server/issues.go`.

| Event | Guard | Effect |
| --- | --- | --- |
| `validateIdentity(repoValid, numberPositive, keyMatches, urlMatches, replyMatches)` | All five booleans true | Validates canonical repository, positive issue number, source key/URL equality, and provider reply match |
| `fastPathReuse(inKnownSchemaIndex)` | `inKnownSchemaIndex` | Authorizes read-only fast-path reuse before calling the remote provider (`Import` and `ImportRemote`) |
| `beginAttempt` | `true` | Starts a fresh import attempt for the same canonical `SourceKey`, resetting `scanState` and `decision` while preserving `anchorCount` |
| `inspectCard(kind)` | `decision = none` | Latches `matchedExisting` on `validSameKeyKnownSchema` or `validSameKeyUnknownSchema` (and `scanError` on `corruptOrReadError`, including missing `source_key`), ignoring `SchemaVersion` differences |
| `decide(identityValid, canonicalFree, alternativeFree)` | `decision = none` | Refuses on `!identityValid ∨ scanState = scanError`; reuses on `matchedExisting`; creates (`createCanonical` → `createAlternative`, incrementing `anchorCount` to `1`) only when `scanState = searching ∧ anchorCount = 0`; otherwise refuses |

Audited theorems (depth 4 differential vectors across `maxAnchors ∈ {1, 2}`): `wellTyped`, `init`/`step_inv`/`reachable_inv`, `unique_anchor_le_one`, `no_second_creation_after_anchor`, `inspectCard_latched`, `existing_known_or_future_schema_always_reuses`, `corrupt_attachment_always_refuses`, `identity_mismatch_always_refuses`, `fast_path_reuse_spec`, `id_fallback_deterministic`, the concrete board-scan theorems `board_first_match_reuses` and `board_first_error_refuses` (covering mixed boards in either scan order), `board_existing_any_schema_reuses`, `board_corrupt_fails_closed`, `board_invalid_identity_refuses`, and `board_unique_anchor`, plus negative controls `neg_control_drop_unknown_schema_match` and `neg_control_drop_corrupt_refusal`. Go shell-to-kernel refinement (including `ImportRemote` fast-path/fallback, mixed corrupt/anchor boards in both orders, future `schema_version = 2` reuse, corrupt and missing-`source_key` fail-closed refusal, ID fallback/exhaustion, identity mismatch, and negative controls) live in `internal/issue/cache_test.go` and `internal/server/issues_test.go`.

**External TCB assumptions:** the Lean 4 kernel and three standard axioms; generator differential compensation at `depth = 4`; exclusive board lock serialization (`ExclusiveBoard`) and atomic card/attachment journal transactions (`internal/board`); accurate filesystem reads of `source/github-issue.json` and external GitHub API / CLI responses.

## Server Receipts and Card Management Guards

`serverreceipt` (`formal/KanderFormal/Machines/ServerReceipt.lean`) and `cardmanagement` (`formal/KanderFormal/Machines/CardManagement.lean`) formalize the single-transaction SQLite server idempotency receipt/replay protocol (including liveness single-slot observations) and the card-management pre-guards across `internal/server/` and `internal/board/`. Both machines generate Go kernels under `internal/statemachine/{serverreceipt,cardmanagement}` and depth-4 differential vectors (`Alphabets/ServerReceipt.lean`: 16 curated events, `maxOps = 2`, 496 state-event rows / 497 lines, 293,320 bytes; `Alphabets/CardManagement.lean`: 29 curated events, 986 state-event rows / 987 lines, 411,366 bytes).

| Machine | Shell entry | Lean proofs |
| --- | --- | --- |
| `serverreceipt` | Request replay, scope validation, staged receipt writes and task observations | `Proofs/ServerReceipt.lean` |
| `cardmanagement` | Card creation, document writes, request confirmation, `move` `applied()` admission guard, assignment, and decision recording/mode changes (`internal/board/card_management_kernel.go`, `sqlite_cards.go`, `update.go`, `confirm.go`, `snapshot.go`, `assignment.go`, `decisions.go`, `transaction.go`; `internal/server/card_management_kernel.go`, `http.go`, `project.go`, `confirm.go`, `assignment.go`, `decisions.go`) | `Proofs/CardManagementSteps.lean` and `Proofs/CardManagement.lean` prove `wellTyped`, `SafetyCert`, `request_card_cannot_enter_todo_without_confirm`, `producer_owned_paths_immutable_via_put` (`archived` blocks `putDocument`, matching `CardLifecycle.updateEvent` and `board.requireNotArchived`), `final_states_block_assign_and_decisions` (both `archived` and `trash` block `assignCard`, `setDecisionMode`, and `recordDecision`), `decision_mode_and_auth_symmetry`, and concrete reachable witnesses from `initial` (`witness_request_reconfirm_after_backlog_return`, `witness_reachable_archived`, `witness_reachable_trash`, `witness_ordinary_card_allows_request_md`, `witness_reachable_assignee_mode`). |

`serverreceipt` models lookup, scope checks, completion and observation validation. The server stages the result and receipt in one SQLite transaction. Its adapter supplies request identity, content digests and serialization under the project lock.

## Startup Open, Reopen, and Lease Recovery

[BoardRecovery](../formal/KanderFormal/Proofs/BoardRecovery.lean) models a project's open, retry and service publication states. [Startup lease recovery](../formal/KanderFormal/Proofs/StartupLeaseRecovery.lean) checks task and integration leases against service time. Serving a reopened project requires publication of the recovered state. The service test gate also checks the goroutine that retries individual project opens.

## Residual Ledger and Workflow Progress

[ResidualLedgerModel](../formal/KanderFormal/Proofs/ResidualLedgerModel.lean) models recording, supersession, effective state, proposal acceptance and preservation of original review evidence. [Witnesses](../formal/KanderFormal/Proofs/ResidualLedgerWitnesses.lean) cover stale references, cross-card batches, insertion order, deferred items and recovery. [UnifiedWorkflowProgress](../formal/KanderFormal/Proofs/UnifiedWorkflowProgress.lean) proves that a successful record operation creates a recorded ledger entry and composes the completion gate with release.

## Review publication

[ReviewPublicationProgress](../formal/KanderFormal/Proofs/ReviewPublicationProgress.lean) checks material digest, revision, standing and replay. The service admits a single inline task, validates current authority and rejects a changed approval. [Client publication](formal-verification-client-publication.md) describes the replay and confirmation protocol. Historical material and list-shaped records remain subject to their original integrity checks.

## v2 State Machine Inventory

The table lists each generated package and its authoritative Lean definition. The registry associates each machine with its vector domain and audited theorem names. Additional companions cover [policy, binding and rename](formal-policy-binding.md) (with the check of stored audit rows and [failed registry writes](formal-policy-binding.md#failed-registry-writes)), [pruning and compaction](formal-prune-compaction-gc.md), [runtime review](formal-verification-client-review-runtime.md), [mechanical review](formal-verification-mechanical.md), [resume](formal-verification-client-resume.md), and [worker and client recovery](formal-verification-worker-client.md).

| Generated package | Machine source |
| --- | --- |
| [`boardimport`](../internal/statemachine/boardimport) | [BoardImport.lean](../formal/KanderFormal/Machines/BoardImport.lean) |
| [`boardrecovery`](../internal/statemachine/boardrecovery) | [BoardRecovery.lean](../formal/KanderFormal/Machines/BoardRecovery.lean) |
| [`cardlifecycle`](../internal/statemachine/cardlifecycle) | [CardLifecycle.lean](../formal/KanderFormal/Machines/CardLifecycle.lean) |
| [`cardmanagement`](../internal/statemachine/cardmanagement) | [CardManagement.lean](../formal/KanderFormal/Machines/CardManagement.lean) |
| [`clientadoption`](../internal/statemachine/clientadoption) | [ClientAdoption.lean](../formal/KanderFormal/Machines/ClientAdoption.lean) |
| [`clientcontinuation`](../internal/statemachine/clientcontinuation) | [ClientTransport.lean](../formal/KanderFormal/Machines/ClientTransport.lean) |
| [`clientcredential`](../internal/statemachine/clientcredential) | [ClientCredential.lean](../formal/KanderFormal/Machines/ClientCredential.lean) |
| [`clientdelivery`](../internal/statemachine/clientdelivery) | [ClientTransport.lean](../formal/KanderFormal/Machines/ClientTransport.lean) |
| [`clientevidence`](../internal/statemachine/clientevidence) | [ClientTransport.lean](../formal/KanderFormal/Machines/ClientTransport.lean) |
| [`clientgcadmission`](../internal/statemachine/clientgcadmission) | [ClientGCAdmission.lean](../formal/KanderFormal/Machines/ClientGCAdmission.lean) |
| [`clientgcremoval`](../internal/statemachine/clientgcremoval) | [ClientGCRemoval.lean](../formal/KanderFormal/Machines/ClientGCRemoval.lean) |
| [`clientlaunchcontrol`](../internal/statemachine/clientlaunchcontrol) | [ClientLaunchReceipt.lean](../formal/KanderFormal/Machines/ClientLaunchReceipt.lean) |
| [`clientlaunchreceipt`](../internal/statemachine/clientlaunchreceipt) | [ClientLaunchReceipt.lean](../formal/KanderFormal/Machines/ClientLaunchReceipt.lean) |
| [`clientlocalguards`](../internal/statemachine/clientlocalguards) | [ClientLocalGuards.lean](../formal/KanderFormal/Machines/ClientLocalGuards.lean) |
| [`clientprojectchange`](../internal/statemachine/clientprojectchange) | [ClientProjectChange.lean](../formal/KanderFormal/Machines/ClientProjectChange.lean) |
| [`clientpublicationchecks`](../internal/statemachine/clientpublicationchecks) | [ClientPublicationRoute.lean](../formal/KanderFormal/Machines/ClientPublicationRoute.lean) |
| [`clientpublicationroute`](../internal/statemachine/clientpublicationroute) | [ClientPublicationRoute.lean](../formal/KanderFormal/Machines/ClientPublicationRoute.lean) |
| [`clientrebind`](../internal/statemachine/clientrebind) | [ClientTransport.lean](../formal/KanderFormal/Machines/ClientTransport.lean) |
| [`clientrename`](../internal/statemachine/clientrename) | [ClientTransport.lean](../formal/KanderFormal/Machines/ClientTransport.lean) |
| [`clientrequestreceipt`](../internal/statemachine/clientrequestreceipt) | [ClientRequestReceipt.lean](../formal/KanderFormal/Machines/ClientRequestReceipt.lean) |
| [`clientresume`](../internal/statemachine/clientresume) | [ClientResume.lean](../formal/KanderFormal/Machines/ClientResume.lean) |
| [`clientreviewpair`](../internal/statemachine/clientreviewpair) | [ClientReviewPair.lean](../formal/KanderFormal/Machines/ClientReviewPair.lean) |
| [`clientreviewruntime`](../internal/statemachine/clientreviewruntime) | [ClientReviewRuntime.lean](../formal/KanderFormal/Machines/ClientReviewRuntime.lean) |
| [`clientworktree`](../internal/statemachine/clientworktree) | [ClientTransport.lean](../formal/KanderFormal/Machines/ClientTransport.lean) |
| [`completionevidence`](../internal/statemachine/completionevidence) | [CompletionEvidence.lean](../formal/KanderFormal/Machines/CompletionEvidence.lean) |
| [`containment`](../internal/statemachine/containment) | [Containment.lean](../formal/KanderFormal/Machines/Containment.lean) |
| [`example`](../internal/statemachine/example) | [Example.lean](../formal/KanderFormal/Machines/Example.lean) |
| [`executionledger`](../internal/statemachine/executionledger) | [ExecutionLedger.lean](../formal/KanderFormal/Machines/ExecutionLedger.lean) |
| [`handoffcontract`](../internal/statemachine/handoffcontract) | [HandoffContract.lean](../formal/KanderFormal/Machines/HandoffContract.lean) |
| [`hostregistry`](../internal/statemachine/hostregistry) | [HostRegistry.lean](../formal/KanderFormal/Machines/HostRegistry.lean) |
| [`integrationaction`](../internal/statemachine/integrationaction) | [IntegrationAction.lean](../formal/KanderFormal/Machines/IntegrationAction.lean) |
| [`integrationclient`](../internal/statemachine/integrationclient) | [IntegrationClient.lean](../formal/KanderFormal/Machines/IntegrationClient.lean) |
| [`integrationclientguards`](../internal/statemachine/integrationclientguards) | [IntegrationClientGuards.lean](../formal/KanderFormal/Machines/IntegrationClientGuards.lean) |
| [`issueassessment`](../internal/statemachine/issueassessment) | [IssueAssessment.lean](../formal/KanderFormal/Machines/IssueAssessment.lean) |
| [`issueimport`](../internal/statemachine/issueimport) | [IssueImport.lean](../formal/KanderFormal/Machines/IssueImport.lean) |
| [`issueresult`](../internal/statemachine/issueresult) | [IssueResult.lean](../formal/KanderFormal/Machines/IssueResult.lean) |
| [`issueresultdecision`](../internal/statemachine/issueresultdecision) | [IssueResultDecision.lean](../formal/KanderFormal/Machines/IssueResultDecision.lean) |
| [`issueresultsave`](../internal/statemachine/issueresultsave) | [IssueResultSave.lean](../formal/KanderFormal/Machines/IssueResultSave.lean) |
| [`memberdelivery`](../internal/statemachine/memberdelivery) | [MemberDelivery.lean](../formal/KanderFormal/Machines/MemberDelivery.lean) |
| [`planevidence`](../internal/statemachine/planevidence) | [PlanEvidence.lean](../formal/KanderFormal/Machines/PlanEvidence.lean) |
| [`projectbinding`](../internal/statemachine/projectbinding) | [ProjectBinding.lean](../formal/KanderFormal/Machines/ProjectBinding.lean) |
| [`projectpolicy`](../internal/statemachine/projectpolicy) | [ProjectPolicy.lean](../formal/KanderFormal/Machines/ProjectPolicy.lean) |
| [`projectrename`](../internal/statemachine/projectrename) | [ProjectRename.lean](../formal/KanderFormal/Machines/ProjectRename.lean) |
| [`residualeffective`](../internal/statemachine/residualeffective) | [ResidualEffective.lean](../formal/KanderFormal/Machines/ResidualEffective.lean) |
| [`residualledger`](../internal/statemachine/residualledger) | [ResidualLedger.lean](../formal/KanderFormal/Machines/ResidualLedger.lean) |
| [`reviewadvance`](../internal/statemachine/reviewadvance) | [ReviewAdvance.lean](../formal/KanderFormal/Machines/ReviewAdvance.lean) |
| [`reviewcompaction`](../internal/statemachine/reviewcompaction) | [ReviewCompaction.lean](../formal/KanderFormal/Machines/ReviewCompaction.lean) |
| [`reviewconclusion`](../internal/statemachine/reviewconclusion) | [ReviewConclusion.lean](../formal/KanderFormal/Machines/ReviewConclusion.lean) |
| [`reviewcycle`](../internal/statemachine/reviewcycle) | [ReviewCycle.lean](../formal/KanderFormal/Machines/ReviewCycle.lean) |
| [`reviewdisposition`](../internal/statemachine/reviewdisposition) | [ReviewDisposition.lean](../formal/KanderFormal/Machines/ReviewDisposition.lean) |
| [`reviewfindings`](../internal/statemachine/reviewfindings) | [ReviewFindings.lean](../formal/KanderFormal/Machines/ReviewFindings.lean) |
| [`reviewmechanical`](../internal/statemachine/reviewmechanical) | [ReviewMechanical.lean](../formal/KanderFormal/Machines/ReviewMechanical.lean) |
| [`reviewobligation`](../internal/statemachine/reviewobligation) | [ReviewObligation.lean](../formal/KanderFormal/Machines/ReviewObligation.lean) |
| [`reviewplan`](../internal/statemachine/reviewplan) | [ReviewPlan.lean](../formal/KanderFormal/Machines/ReviewPlan.lean) |
| [`reviewpublication`](../internal/statemachine/reviewpublication) | [ReviewPublication.lean](../formal/KanderFormal/Machines/ReviewPublication.lean) |
| [`reviewrun`](../internal/statemachine/reviewrun) | [ReviewRun.lean](../formal/KanderFormal/Machines/ReviewRun.lean) |
| [`rosterassembly`](../internal/statemachine/rosterassembly) | [RosterAssembly.lean](../formal/KanderFormal/Machines/RosterAssembly.lean) |
| [`serverclaim`](../internal/statemachine/serverclaim) | [ServerClaim.lean](../formal/KanderFormal/Machines/ServerClaim.lean) |
| [`serverdelivery`](../internal/statemachine/serverdelivery) | [ServerDelivery.lean](../formal/KanderFormal/Machines/ServerDelivery.lean) |
| [`serverintegration`](../internal/statemachine/serverintegration) | [ServerIntegration.lean](../formal/KanderFormal/Machines/ServerIntegration.lean) |
| [`serverreceipt`](../internal/statemachine/serverreceipt) | [ServerReceipt.lean](../formal/KanderFormal/Machines/ServerReceipt.lean) |
| [`serverrequest`](../internal/statemachine/serverrequest) | [ServerRequest.lean](../formal/KanderFormal/Machines/ServerRequest.lean) |
| [`startorder`](../internal/statemachine/startorder) | [StartOrder.lean](../formal/KanderFormal/Machines/StartOrder.lean) |
| [`workeranswerreplay`](../internal/statemachine/workeranswerreplay) | [WorkerAnswerReplay.lean](../formal/KanderFormal/Machines/WorkerAnswerReplay.lean) |
| [`workerdelivery`](../internal/statemachine/workerdelivery) | [WorkerDelivery.lean](../formal/KanderFormal/Machines/WorkerDelivery.lean) |
| [`workerguards`](../internal/statemachine/workerguards) | [WorkerGuards.lean](../formal/KanderFormal/Machines/WorkerGuards.lean) |
| [`workerhandover`](../internal/statemachine/workerhandover) | [WorkerHandover.lean](../formal/KanderFormal/Machines/WorkerHandover.lean) |
| [`workerschedule`](../internal/statemachine/workerschedule) | [WorkerSchedule.lean](../formal/KanderFormal/Machines/WorkerSchedule.lean) |
