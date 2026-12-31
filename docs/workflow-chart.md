# Workflow chart

The options panel shows one workflow preview for all task sizes. It displays all four execution tiers and uses the existing default `large` review settings. `internal/flow` reads the in-memory options-session configuration; `internal/tui` renders the result without changing configuration or performing any workflow action.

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

The main path means that the applicable release conditions have been satisfied. The chart omits a separate self-check node, review-trigger decisions, user-decision boxes, pause nodes, mechanical-fix exceptions, and integration rework. Those rules still apply; omission is not permission to bypass a gate. The executing agent decides which Security findings need a fix and documents any retained risk. The Security repair loop returns only to Security and does not reopen PMQA, per `rules/snippets/review-run.md` "Carrying Conclusions Forward".

## Configuration projection

- The plan-confirmation, delivery-and-integration, and completion nodes are always visible, because every rule file applies.
- A role with policy `skip` has no visible node or loop; the surrounding main-path nodes connect directly. `auto` remains visible as conditional because the options page has no concrete task to classify. `required` applies only when review is triggered, subject to higher-precedence instructions.
- A role with policy `self` keeps its node and its repair loop, because the executing agent reviews its own delivery under the same conditions as `auto` and in the same stage order. The node shows the self-review mode and no reviewer, model, or effort.
- In combined mode, the chart shows one `PMQA+Security` node when a reviewer can run both stages (neither is `skip` or `self`) and a combined reviewer is configured. The legacy fallback shows the same node when the separate roles select one Agent. The node displays the effective combined model and effort and is `required` only when both stages are required. The loop represents each role’s separate incremental reviews. When one stage is skipped or self-reviewed, the other external stage keeps its own role label and displays the configured combined model and effort.
- The chart shows the main workflow. Self-checks, reporting and collaboration rules do not add nodes.

This preview does not infer natural-language project exceptions, user instructions, review-trigger facts, or live execution status. A repository-specific exemption still takes precedence during execution even when its configured role is visible here.

## Model and rendering

`Chart` carries the review `SIZE` scale, ordered `Executions` nodes (`frontier`, `hard`, `standard`, `routine` in the TUI), and ordered review stages. `Node` carries `Tier` (for execution nodes), model, and effort plus role and policy for review nodes. `Stage` keeps stable PMQA/Security positions in the model, or holds the single `combined` stage (`flow.StageCombined`); empty stages are omitted by the renderer. As before, an unresolvable role policy contributes no node.

Execution and review models reuse the existing configuration resolution helpers, including four-tier execution keys (with legacy `large`/`small` folding, adjacent-tier fallback, and shared `model` fallback; every configuration write writes only the four-tier keys) and per-scale review overrides. Effort appears only for agents that support it; empty models use the localized CLI-default label. The execution box lists one line per tier (`<tier>: <model> (<effort>)`) in wide layouts and wraps lines to fit narrow panels; each visible review role has one box, with its model below its role and policy title.

Wide layouts draw a single repair box to the right of each review node. Its return rail is labeled as incremental re-review and returns to that same role. Narrow layouts wrap the branch labels below the node and explicitly name the return role. Skipped stages create no blank gaps, and every rendered line fits the panel's width. Full model values remain available in the model settings when the diagram clips a long value.

Labels use the English, Chinese, and Japanese flow catalogs. Global and project scope tabs, unsaved configuration previews, and keyboard/mouse scrolling remain available.
