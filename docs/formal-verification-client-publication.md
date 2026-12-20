# Client review publication

[ReviewAuthority](../internal/remote/publication.go) accepts a single task. It rejects other target counts before opening the publication history. The [Lean model](../formal/KanderFormal/Machines/ClientPublicationRoute.lean) distinguishes the authority decision from checks on individual records.

## Authority and confirmation

When the task has a live holder, the client first checks local authority. A matching generation takes the direct path. A stale nonzero generation also goes to the server, which enforces the current lease. A missing credential for a live holder is denied. If no live claim is needed and no saved result applies, the client uses ordinary direct submission.

A saved result must match the operation, normalized material and requested task. Only a published result can be replayed. The client reads current authority again before replay. A live claim for that task takes the direct path. A released claim permits reading the saved result. Every successful authority transition leaves the initial phase, so a single attempt cannot select a second route.

Confirmation requires a publication with exactly one task and a local credential that has not been marked lost. The requested task must match the publication. The approval uses the stored digest, revision and generation. Reading a historical approval requires agreement on all three values.

## Recovery boundaries

The history lock serializes access to recorded IDs. Reading a malformed record fails. A known ID can be reused at the limit of 256 entries. Appending a new ID at that limit is denied. A missing service record is skipped, while a conflicting operation or payload stops replay. A prepare miss can consult a recorded binary version for compatibility. The frozen material check models how [historical records](../internal/remote/publication_legacy_test.go) were written.

## Proof and test scope

[Transition proofs](../formal/KanderFormal/Proofs/ClientPublicationRoute.lean) and [recovery proofs](../formal/KanderFormal/Proofs/ClientPublicationProgress.lean) register 25 theorems covering both authority events, the nine checks, route exclusivity, missing credentials, replay eligibility, confirmation, stale approvals, history bounds and legacy migration.

| Kernel | Replay |
| --- | --- |
| `clientpublicationroute` | 20 state-event pairs through depth five, including every combination of direct and stale authority |
| `clientpublicationchecks` | 144 rows for all Boolean inputs and ledger counts 0, 1, 255, 256 and 257 |

[Local action tests](../internal/remote/local_action_test.go), [material tests](../internal/remote/publication_material_test.go) and [single-task review tests](../internal/remote/single_member_review_test.go) exercise the Go adapter. The proofs assume accurate credential lookup, normalized payloads, hashing, file locking and atomic replacement. The service supplies immutable receipts and checks the current claim.
