# Scheduled execution

## Create and start

For option 2 prepare all ordinary or linear cards in backlog, including self-review, applicable independent review and checks. Create successors first so each predecessor can set one `- HANDOFF_TO: <task-id>` in its header. Omit the field on the last card. Keep the same integration target throughout a chain. Use `PREREQUISITES` for external deliveries, naming the tail when depending on another chain. Never grant an external dependency implicitly.

Read the start contract. Run `kander start plan <task-id>...` for exactly the confirmed scope. Include every unstarted chain member. Check the repository, host, policy, targets, ordering and possible parallel work against the decision. A changed plan needs fresh approval. For an unchanged explicit option 2 decision, run `kander start authorize` with those IDs, identical overrides, `--confirm` from the preview, `--by`, `--source` and `--decision` referring to that decision. Creation alone grants nothing. Report the authorization ID, host and status command. The creator may close. Ordinary cards use normal execution, review, delivery, reporting and dismissal rules.

## Supervised checkout

Stay on the current branch. Read `kander start status <task-id> --json` and follow `kander next`. Preserve other stages and their records. Never integrate, dismiss, remove the checkout, launch a successor or move the card to review or done yourself. A failed stage must report the blocker and stop.

- With `KANDER_HANDOFF_STAGE`, implement and validate this card. Record the implementation, checks and issues. Commit changes and leave a clean tree. Write a UTF-8 JSON object to that environment path with nonempty string fields `acceptance`, `known_issues` and `interfaces`. Exit successfully. The original host waits for all descendants to exit before it submits the handoff.
- With `KANDER_HANDOFF_TAIL`, act as the final executor. Read every contract in `review.cards`, fix the whole chain and verify each criterion. Use the chain review size, frozen base and actual HEAD even for equal commits. Before review, publish `handoff/<HEAD>.json` with `kander update`. Set `commit` to HEAD and `cards` in review order. Copy each `task_id` and `digest`, add nonempty `verification` and `risks`, and supply `criteria` in contract order, each with boolean `passed` and nonempty `evidence`. Reassess after fixes and obtain incremental review. Close and seal only with passing evidence. Record acceptance, residuals and a summary or report in the tail language covering every stage and any no-delivery reason. Exit successfully to let the host confirm the result, dismiss predecessors, clean up and publish the report.

Write the final narrative in the tail language. Generated labels support English, Chinese, Japanese, Korean and German. For other languages include a `report_labels` object in the cumulative JSON before review. Translate every key below into a short single-line label (up to 256 UTF-8 bytes). A passing assessment with missing translations is refused before it can freeze. Supply the missing keys and submit again at the same commit.
`report`, `target`, `delivery`, `unchanged` (no delivery because all commits equal the baseline), `implementation`, `stage`, `acceptance`, `risks`, `tests`, `reviews`, `residuals`, `dismiss`, `cleanup`, `total`, `recover`, `unknown`, `pending`, `cleaning`, `retained`, `worktree`, `branch`, `evidence`, `removed`, `complete`, `no_session`, `exited`, `dismissed`, `failed` and `unconfirmed`.

Inspect `kander start status <task-id>` on uncertainty. Reconcile signed operations with `kander start recover <task-id>` on the original host. Preserve unresolved sessions and files. Read the durable summary with `kander start report <task-id>`.
