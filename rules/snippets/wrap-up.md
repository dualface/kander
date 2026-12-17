# Executing Agent Wrap-Up

This snippet is read when a `notify --kind wrap-up` dispatch arrives.

**Executing Agent Wrap-Up**

1. Start the round with the holder steps of `snippets/commands/notify.md` "Holder steps for a proposal", before any other work and before the proposal's `confirm_by`: write the `dispatch` object of the request unchanged to an intent file, run `kander dispatch prepare` on it, then the ID/epoch-bound `kander move <task-id> working --dispatch-id <id> --execution-epoch <epoch>`. Continue only when the move reports `replayed=false`.
2. Confirm per `snippets/git-integrate.md` "Integration and Cleanup" that this card's changes are in its integration target. If this fails, preserve the working state and report to the orchestrator. Never judge ancestry with the pre-rebase SHA.
   - Direct integration: `git merge-base --is-ancestor` with the final group HEAD, plus the notice's statement that this card's changes are included.
   - PR: the merged criteria and the `source_commit`/`rebased_base` mapping given in the notice.
3. Delete this card's remote task branches per `snippets/git-integrate.md` "Cleanup Preconditions", without touching the group worktree or branch. Kander removes the local worktree and task branch, and deletes the evidence refs once the whole group is finished (`snippets/commands/dispatch.md` "Distributed wrap-up evidence").
4. Complete the records through the controlled update entrance, before completion, because a card in `done/` takes no further update:
   - The summary's review and wrap-up parts: role conclusions or N/A, applicable rounds, final commit, group branch and integration target results.
   - The group-level unresolved items the notice assigns to this card: add them to its completion record (`kander residual record` with the ID/epoch of the dispatch prompt).
5. Run the completion command from the dispatch prompt, `kander move <task-id> done --result completed --dispatch-id <id> --execution-epoch <epoch> --delivery-commit <source_commit>`, and the targeted `kander check <task-id>`.
   - The delivery commit is the `source_commit` of the wrap-up evidence, not this card's own final commit. Read it from `intent.evidence.wrap_up.git.source_commit` in the output of `kander dispatch show <task-id> <dispatch-id>` (it equals `intent.base`, and is readable once `kander dispatch prepare` ran), or from `source_commit` in `kander show --document dispatches/<dispatch-id>/integration.json <task-id>`.
   - A wrap-up completion takes no `--disposition`: `dispatches/<dispatch-id>/integration.json` is read-only evidence, not a disposition artifact.
   - Kander refuses either mistake with `board.dispatch_evidence_invalid` and names the expected `source_commit`.
6. Report per the applicable `KANDER-REPORTING-RULES.md` template or the user's format. End the turn and keep the interactive CLI session waiting for the dismiss decision.

- The orchestrator does not modify the delivery, acceptance, and verification records written before the card moved into `review/`.
