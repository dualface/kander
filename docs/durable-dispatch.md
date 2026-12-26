# Historical dispatch records

Task groups and dispatches were retired starting in protocol 17 (current builds use protocol 19), keeping completed records as read-only evidence. Current servers seal an existing unsealed registry automatically on startup, accept v1 board imports containing legacy task groups and `dispatches/` records without blocking ordinary cards, and allow converting unfinished legacy group cards into ordinary cards via `kander update` of `spec.md` (or moving them to `archived`/`trash`). See [Retiring task groups and orchestration](group-retirement.md) for details and for the optional offline retirement procedure when a checked, attested switch is needed.

For current work, follow [single-card review and fixes](review-disposition.md), [task delivery](distributed-integration.md) and [linear checkout handoffs](handoff-contract.md). Notes and recovery use the task’s own execution identity. See [launch and delivery](launch-and-delivery.md#resume).
