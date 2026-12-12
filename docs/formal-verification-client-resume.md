# Native resume, takeover and release verification

[ClientResume](../formal/KanderFormal/Machines/ClientResume.lean) models the command journal and the observations it takes from the child launch. Its [proofs](../formal/KanderFormal/Proofs/ClientResume.lean) and vector settings enter the registry through [WorkerClientRecovery](../formal/KanderFormal/Alphabets/WorkerClientRecovery.lean). The [generated kernel](../internal/statemachine/clientresume/zz_generated.go) runs in the CLI through [resume_kernel.go](../internal/launch/resume_kernel.go).

## Two journal boundaries

The command receipt stores the frozen logical launch input. The task and the command execution ID in the native decision select one child receipt. The child execution ID identifies the successor. The two IDs have distinct roles.

| Command phase | Observations and permitted effects |
| --- | --- |
| Prepared | A live executor can receive a notification. Continuing a stopped local executor freezes the native decision and flushes the pending command before launching. |
| Pending | Before handoff, an absent, prepared or session-ready child permits a fresh decision under the same command ID. After handoff the command reopens the same child. A retry can inspect a failed or unresolved launch without issuing a fresh command. |
| Pending after child success | Before queuing a round, the completed child must match the frozen input, task and returned execution. A new round must return a current, non-rejected, non-superseded request before the command records completion. |
| Complete | A replay returns historical display facts. A later stop of the same locally held execution permits rotating the command identity. An older completion cannot rotate it for a different execution. |

[The launcher gate](../internal/launch/launch_gate.go) runs before side effects and again under the receipt lock. [Implicit resume](../internal/launch/remote_native_command.go) shares one local observation and one execution record across its checks. [Explicit resume](../internal/launch/remote_resume_cmd.go) checks the decision, bound dispatch and retry identity. The client checks execution identity and generation together when selecting a local credential and when matching a prior proposal to a takeover.

## Stop evidence

[Restart](../internal/launch/remote_restart.go) requires holder evidence and proof of stop to replace an active claim. The service arbitrates takeover of an expired claim. A native continuation also requires local identity and rejects an unsent agent command as evidence of an existing session. [Release](../internal/launch/remote_release.go) requires a credential and a stopped observation. The [declaration guards](../internal/launch/remote_unresumable.go) restrict a user-declared stop to eligible self-claims or legacy launcherless takeovers outside groups with no recorded local process or location. The latter also requires a successful receipt lookup proving absence or another task.

## Proof and test scope

The 47 audited theorems include exact specifications for all 36 events, the reachable phase bound, refusal of stale requests and mismatched children, and refusal of restart or release without stop evidence. Once failures cease, every reachable command phase has a suffix of at most two events to completion under successful child and round observations. An unresolved child still requires reconciliation before those observations can hold.

The differential tests use all 1,062 state and event pairs at depth three plus two retry traces. [Negative controls](../internal/launch/resume_kernel_test.go) cover refusal before journal mutation, mismatched execution or dispatch, and a failed pending flush followed by retry. [Re-decision tests](../internal/launch/native_receipt_redecide_test.go) and [lost-response recovery](../internal/launch/native_command_recovery_test.go) exercise both sides of the handoff. [Self-claim](../internal/launch/self_claim_release_remote_test.go) and [launcherless takeover](../internal/launch/takeover_pending_release_remote_test.go) tests check declaration exclusions.

The kernel consumes equality and observation facts projected by Go. Receipt locking, atomic replacement and flush, trusted local storage, terminal probes, transport behavior and service claim fencing remain external assumptions. The model neither changes the receipt schema nor guarantees progress under permanent storage or service failure.
