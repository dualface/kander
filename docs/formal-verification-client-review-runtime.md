# Client review runtime and combined review recovery

The [runtime machine](../formal/KanderFormal/Machines/ClientReviewRuntime.lean) governs one lock acquisition for a single run. The [pair machine](../formal/KanderFormal/Machines/ClientReviewPair.lean) governs preparation of the PMQA and Security runs for a single combined invocation. [ReviewPublication](../formal/KanderFormal/Alphabets/ReviewPublication.lean) registers both with the generator and axiom audit.

## Runtime ownership

The [remote store](../internal/review/remote_store.go) locks the stable sibling file first, then the run directory's runtime lock. Only a holder of both can bind the private 32-byte writer secret. The store serializes writer operations with unlock and discards its in-memory writer on release. A stale unlock cannot revoke a later lock acquisition. The service checks the secret against the original writer and checks execution authority separately.

[The runtime adapter](../internal/review/runtime_kernel.go) records a digest of the prepared input. A replay must use the same identity. A missing server run with a pending finalization cannot start fresh. [The archive driver](../internal/review/archive.go) admits only a newly prepared run for launch and recovers existing runs without invoking the reviewer.

| Last durable observation | Same-ID retry |
| --- | --- |
| Unfinished run without a pending file | Record interruption and freeze available staging artifacts. |
| Unfinished run with a pending file | Validate the frozen input and submit the saved request, including the original report and artifact bytes. Never replace it with interruption material. |
| Server finalized, publication missing or uncertain | Restore the finalized phase and retry publication. |
| All members published | Verify the status response before removing the pending file. The normal GC protocol controls the remaining runtime directory. |

The writer flushes the secret before use and the pending file before submitting finalization. A failed flush stops the call. A retry after the server committed but the response was lost discovers the server phase on prepare.

## One-sided preparation

[Combined review](../internal/review/combined.go) locks both run IDs in role order. [The pair adapter](../internal/review/combined_kernel.go) classifies the existing runs under those locks. With neither present, the client obtains both authorizations, then prepares PMQA followed by Security. Only two fresh, matching prepares can launch a reviewer. With both present the command recovers both.

If the second prepare fails after the first succeeded, retrying the same combined invocation recovers the lone run with the original settings. It finalizes an unfinished run as interrupted, retries any outstanding publication and returns status 2. It cannot start a reviewer or invent the missing result. A new combined review uses a new run ID. A completed, published legacy single-role run sharing a derived ID remains ineligible for this recovery.

## Evidence and assumptions

The [runtime proofs](../formal/KanderFormal/Proofs/ClientReviewRuntime.lean) and [pair proofs](../formal/KanderFormal/Proofs/ClientReviewPair.lean) register 46 theorems. They cover the exact guards, exclusion within a lock epoch, refusal to overwrite pending evidence or clean before publication, both server observations on restart, both authorizations before prepare, and recovery from one-sided preparation. The generated Go packages [clientreviewruntime](../internal/statemachine/clientreviewruntime/zz_generated.go) and [clientreviewpair](../internal/statemachine/clientreviewpair/zz_generated.go) use depth-two differential vectors and seven longer traces checked step by step against Lean.

[Writer and refusal tests](../internal/review/runtime_kernel_test.go), [finalization outage tests](../internal/review/remote_store_integration_test.go), [publication retry after upgrade](../internal/review/remote_store_upgrade_test.go) and [combined preparation failure tests](../internal/review/combined_remote_test.go) exercise the shell. Physical lock exclusion, atomic writes and flushes, the projected identity and publication facts, service authorization, and eventual successful transport remain assumptions. The recovery traces assume the original inputs, settings and authority remain available.
