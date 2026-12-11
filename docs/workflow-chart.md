# Workflow chart

The options panel shows a compact preview of the configured main path for one task scale. `internal/flow` reads the in-memory options-session configuration; `internal/tui` renders the result without changing configuration or performing any workflow action.

## Main path

```mermaid
flowchart TD
    A[Confirm plan] --> B[Execute and verify]
    B --> P[PMQA]
    P --> S[Security]
    S --> D[Deliver and integrate]
    D --> E[Done]
    P -->|Needs fix| PF[Fix and verify]
    PF -->|Incremental re-review| P
    S -->|Choose to fix| SF[Security fix and verify]
    SF -->|Incremental re-review| S
```

The main path means that the applicable release conditions have been satisfied. The chart omits a separate self-check node, review-trigger decisions, user-decision boxes, pause nodes, mechanical-fix exceptions, and integration rework. Those rules still apply; omission is not permission to bypass a gate. The executing agent decides which Security findings need a fix and documents any retained risk. The Security repair loop returns only to Security and does not reopen PMQA, per `rules/KANDER-REVIEW-RULES.md` "Carrying Conclusions Forward".

## Configuration projection

- The plan-confirmation, delivery-and-integration, and completion nodes are always visible, because every rule file applies.
- A role with policy `skip` has no visible node or loop; the surrounding main-path nodes connect directly. `auto` remains visible as conditional because the options page has no concrete task to classify. `required` applies only when review is triggered, subject to higher-precedence instructions.
- A scale whose `review_mode` is `combined` shows one `PMQA+Security` node with one repair loop in place of the two review nodes, when neither role is `skip` and `config.ReviewerFor` selects the same reviewer for both. The node shows the PMQA model and effort, which the combined reviewer runs with, and is `required` only when both roles are. Otherwise the chart keeps the two nodes, because the combined review cannot run. The loop stands for the incremental re-review of each role on its own, which follows the combined first round.
- Self-check, reporting details, collaboration rules, and task-group orchestration do not add nodes. The chart is a main-path overview, not a complete task-group state machine.

This preview does not infer natural-language project exceptions, user instructions, review-trigger facts, or live execution status. A repository-specific exemption still takes precedence during execution even when its configured role is visible here.

## Model and rendering

`Chart` carries the review `SIZE` scale, ordered `Executions` nodes (`frontier`, `hard`, `standard`, `routine` on the `large` tab; `standard` and `routine` on the `small` tab), and ordered review stages. `Node` carries `Tier` (for execution nodes), model, and effort plus role and policy for review nodes. `Stage` keeps stable PMQA/Security positions in the model, or holds the single `combined` stage (`flow.StageCombined`); empty stages are omitted by the renderer. As before, an unresolvable role policy contributes no node.

Execution and review models reuse the existing configuration resolution helpers, including four-tier execution keys (with legacy `large`/`small` folding, adjacent-tier fallback, and shared `model` fallback; every configuration write writes only the four-tier keys) and per-scale review overrides. Effort appears only for agents that support it; empty models use the localized CLI-default label. The execution box lists one line per tier (`<tier>: <model> (<effort>)`) in wide layouts and wraps lines to fit narrow panels; each visible review role has one box, with its model below its role and policy title.

Wide layouts draw a single repair box to the right of each review node. Its return rail is labeled as incremental re-review and returns to that same role. Narrow layouts wrap the branch labels below the node and explicitly name the return role. Skipped stages create no blank gaps, and every rendered line fits the panel's width. Full model values remain available in the model settings when the diagram clips a long value.

Labels use the English, Chinese, and Japanese flow catalogs. Task-scale switching, scope tabs, unsaved configuration previews, and keyboard/mouse scrolling remain available.
