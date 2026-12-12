# Client review publication

[ReviewAuthority](../internal/remote/publication.go) obtains a proof for one review operation. The [Lean model](../formal/KanderFormal/Machines/ClientPublicationRoute.lean) separates the ordered attempt from the observations made during that attempt. [The Go adapter](../internal/remote/publication_kernel.go) rejects a refused step without changing the current route.

## Authority and confirmation

A current single-member holder takes the direct path before accessing the shared replay directory. A stale credential from a process outside the group goes directly to the server for a takeover decision. A coordinator without the current credential can proceed to replay or joint publication, except for a holder-only disposition. An unrelated caller without a proof is refused.

A saved single-member result is checked against the calling process and live membership again. A published result remains available after release and takes priority over a new coordinator write. For a fresh write, [coordinatorAuthority](../internal/remote/coordinator_review.go) checks the group, review state, holder credentials and dispatches through the existing coordinator evidence guards. The server verifies the authority and membership versions.

A joint attempt freezes the material and records its ID before preparing the publication. The client confirms locally held generations. For another holder it checks the digest, revision and generation of the recorded approval. A missing or mismatched approval leaves the attempt pending even when every later member is confirmed. Review requests for the same generation naming the publication suppress another request unless superseded. This comparison ignores the surrounding localized wording. The request key includes the exact wording for idempotent retries.

## Recovery boundaries

| Last successful effect | Behavior on retry |
| --- | --- |
| [Frozen material](../internal/remote/publication_material.go) | The lock on `review-material/<sha256>.json` protects the first bytes. Equivalent verification material reuses them. A mismatch fails without replacement. The key includes the operation and the ordered, versioned members. |
| [Recorded ID](../internal/remote/publication_replay.go) | The lock on `review-operations/<sha256>.json` serializes reads and appends. A duplicate succeeds at 256 entries. An extra ID, an invalid record or a count above 256 cannot trigger a write. |
| Prepared publication or sent request | The immutable ID identifies the same preparation. Rechecking approvals and outstanding requests resumes the confirmation pass. |
| Published result | The newest matching published result is returned. A missing server record is skipped. An operation or material conflict stops replay. A prepare miss with a recorded binary version can consult the older version-keyed history. The legacy lock is released before migrating a hit to the current key. |

The verification key retains the binary version. Only prepare replay drops it. Regenerated verification timestamps and delivery statistics are normalized for the operations that carry them. The first actual payload retains its original values.

## Proof and test scope

[Transition proofs](../formal/KanderFormal/Proofs/ClientPublicationRoute.lean) and [recovery proofs](../formal/KanderFormal/Proofs/ClientPublicationProgress.lean) register 35 theorems. They cover every event, route exclusion, an arbitrary list of pending observations, arbitrary ledger lengths, the production bound of 256, frozen retries, legacy migration and request deduplication. The [registry](../formal/KanderFormal/Alphabets/ClientPublicationRoute.lean) generates two differential suites.

| Kernel | Replay |
| --- | --- |
| `clientpublicationroute` | 130 state-event rows for 13 representative events through depth five |
| `clientpublicationchecks` | 176 rows for all Boolean inputs and ledger counts 0, 1, 255, 256 and 257 |

[Negative controls](../internal/remote/publication_kernel_test.go) exercise two writers competing for the last slot, invalid history, conflicting material, terminal route refusals and a stale approval followed by a valid one. [Upgrade tests](../internal/remote/prepare_replay_test.go) and [request tests](../internal/remote/publication_request_test.go) cover migration and localized retries.

The model assumes correct credential lookup, membership enumeration, payload normalization, hashing, file locking and atomic replacement. The service supplies immutable publications and enforces claim and coordinator authority. Recovery requires successful subsequent reads and writes. Deduplication depends on the requests visible to the client and server idempotency for concurrent identical keys.
